package transport

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/security"
)

const (
	fleetProxyTimeout  = 4 * time.Second
	maxFleetRespBytes  = 4 << 20
	fleetCredKeyPrefix = "fleet_cred_"
)

type fleetHostPublic struct {
	domain.FleetHostRef
	HasCredential bool `json:"hasCredential"`
}

func (s *Server) findFleetHost(hostID string) (domain.FleetHostRef, bool) {
	deck := s.store.GetDeck()
	for _, h := range deck.FleetHosts {
		if h.ID == hostID {
			return h, true
		}
	}
	return domain.FleetHostRef{}, false
}

func (s *Server) handleFleetHostsList(w http.ResponseWriter, _ *http.Request) {
	deck := s.store.GetDeck()
	out := make([]fleetHostPublic, 0, len(deck.FleetHosts))
	for _, h := range deck.FleetHosts {
		hasCred := false
		if s.escrow != nil && h.ID != "" {
			if _, ok := s.escrow.GetSecret(fleetCredKeyPrefix + h.ID); ok {
				hasCred = true
			}
		}
		out = append(out, fleetHostPublic{
			FleetHostRef:  h,
			HasCredential: hasCred,
		})
	}
	WriteJSON(w, http.StatusOK, map[string]any{"hosts": out})
}

func (s *Server) handleFleetCredentialSet(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("id"))
	if _, ok := s.findFleetHost(hostID); !ok {
		WriteError(w, http.StatusNotFound, "fleet host not found")
		return
	}
	var body struct {
		Credential string `json:"credential"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	cred := strings.TrimSpace(body.Credential)
	if cred == "" || len(cred) > 1024 {
		WriteError(w, http.StatusBadRequest, "credential must be 1..1024 bytes")
		return
	}
	if s.escrow == nil {
		WriteError(w, http.StatusInternalServerError, "secret escrow unavailable")
		return
	}
	if err := s.escrow.SetSecret(fleetCredKeyPrefix+hostID, cred); err != nil {
		WriteError(w, http.StatusInternalServerError, "failed to store fleet credential")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "hostId": hostID, "hasCredential": true})
}

func (s *Server) handleFleetCredentialDelete(w http.ResponseWriter, r *http.Request) {
	hostID := strings.TrimSpace(r.PathValue("id"))
	if _, ok := s.findFleetHost(hostID); !ok {
		WriteError(w, http.StatusNotFound, "fleet host not found")
		return
	}
	if s.escrow == nil {
		WriteError(w, http.StatusInternalServerError, "secret escrow unavailable")
		return
	}
	if err := s.escrow.DeleteSecret(fleetCredKeyPrefix + hostID); err != nil {
		WriteError(w, http.StatusInternalServerError, "failed to delete fleet credential")
		return
	}
	WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "hostId": hostID, "hasCredential": false})
}

func (s *Server) handleFleetTelemetry(w http.ResponseWriter, r *http.Request) {
	s.proxyFleetGET(w, r, "/api/v1/telemetry")
}

func (s *Server) handleFleetDeck(w http.ResponseWriter, r *http.Request) {
	s.proxyFleetGET(w, r, "/api/v1/deck")
}

func (s *Server) handleFleetCommand(w http.ResponseWriter, r *http.Request) {
	dc, _ := DeviceFromRequest(r)
	hostID := strings.TrimSpace(r.PathValue("hostId"))
	host, ok := s.findFleetHost(hostID)
	if !ok {
		WriteError(w, http.StatusNotFound, "fleet host not found")
		return
	}
	var req CommandRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid command JSON")
		return
	}
	switch req.Action {
	case "state.sync":
	case "media.cmd", "audio.set", "audio.profile.apply":
		if !dc.HasScope(domain.ScopeAudioWrite) {
			WriteError(w, http.StatusForbidden, "fleet audio/media command requires scope audio:write")
			return
		}
	case "macro.exec":
		armTok := strings.TrimSpace(r.Header.Get(security.ArmTokenHeader))
		if armTok == "" {
			armTok = strings.TrimSpace(req.ArmToken)
		}
		if !dc.HasScope(domain.ScopeOpsAdmin) || !s.ConsumeArmToken(armTok, dc.Device.ID, domain.ScopeOpsAdmin) {
			WriteError(w, http.StatusForbidden, "fleet macro.exec requires ARMED interlock for ops:admin")
			return
		}
	default:
		WriteError(w, http.StatusForbidden, fmt.Sprintf("command %q not allowlisted for fleet proxy", req.Action))
		return
	}

	// Never forward the caller's local armToken to remote peers.
	req.ArmToken = ""
	rawBody, err := json.Marshal(req)
	if err != nil {
		WriteError(w, http.StatusBadRequest, "failed to encode command")
		return
	}
	s.proxyFleetRequest(w, r.Context(), host, http.MethodPost, "/api/v1/command", rawBody, nil)
}

func (s *Server) proxyFleetGET(w http.ResponseWriter, r *http.Request, remotePath string) {
	hostID := strings.TrimSpace(r.PathValue("hostId"))
	host, ok := s.findFleetHost(hostID)
	if !ok {
		WriteError(w, http.StatusNotFound, "fleet host not found")
		return
	}
	s.proxyFleetRequest(w, r.Context(), host, http.MethodGet, remotePath, nil, nil)
}

func (s *Server) proxyFleetRequest(
	w http.ResponseWriter,
	ctx context.Context,
	host domain.FleetHostRef,
	method, remotePath string,
	body []byte,
	extraHeaders map[string]string,
) {
	if s.escrow == nil {
		WriteError(w, http.StatusInternalServerError, "secret escrow unavailable")
		return
	}
	cred, ok := s.escrow.GetSecret(fleetCredKeyPrefix + host.ID)
	if !ok || strings.TrimSpace(cred) == "" {
		WriteError(w, http.StatusPreconditionRequired, "fleet host has no escrowed credential")
		return
	}

	reqCtx, cancel := context.WithTimeout(ctx, fleetProxyTimeout)
	defer cancel()

	client, tr, targetBase, err := buildFleetHTTPClient(reqCtx, host)
	if err != nil {
		WriteError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer tr.CloseIdleConnections()

	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(reqCtx, method, targetBase+remotePath, bodyReader)
	if err != nil {
		WriteError(w, http.StatusBadGateway, "invalid fleet target request")
		return
	}
	req.Header.Set("Authorization", "Bearer "+cred)
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		WriteError(w, http.StatusBadGateway, "fleet host request failed: "+err.Error())
		return
	}
	defer func() { _ = resp.Body.Close() }()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxFleetRespBytes))
	if err != nil {
		WriteError(w, http.StatusBadGateway, "failed reading fleet host response")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBytes)
}

func buildFleetHTTPClient(ctx context.Context, host domain.FleetHostRef) (*http.Client, *http.Transport, string, error) {
	if err := domain.ValidateFleetOrigin(host.Origin); err != nil {
		return nil, nil, "", err
	}
	u, err := url.Parse(strings.TrimSpace(host.Origin))
	if err != nil {
		return nil, nil, "", err
	}
	scheme := strings.ToLower(u.Scheme)
	hostname := u.Hostname()
	port := u.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}

	pinnedIP, err := resolveLANFleetIP(ctx, hostname)
	if err != nil {
		return nil, nil, "", err
	}
	dialAddr := net.JoinHostPort(pinnedIP.String(), port)

	var tlsCfg *tls.Config
	if scheme == "https" {
		wantFP := strings.ToLower(strings.TrimSpace(host.CertFP))
		wantBytes, err := hex.DecodeString(wantFP)
		if err != nil || len(wantBytes) != 32 {
			return nil, nil, "", errors.New("fleet host requires valid 64-hex certFp for https")
		}
		tlsCfg = &tls.Config{
			InsecureSkipVerify: true, // Verified via TOFU SHA-256 leaf fingerprint below.
			MinVersion:         tls.VersionTLS12,
			ServerName:         hostname,
			VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
				if len(rawCerts) == 0 {
					return errors.New("fleet host presented no TLS certificate")
				}
				sum := sha256.Sum256(rawCerts[0])
				if subtle.ConstantTimeCompare(sum[:], wantBytes) != 1 {
					return errors.New("fleet host TLS certificate fingerprint mismatch (TOFU pin violation)")
				}
				return nil
			},
		}
	}

	dialer := &net.Dialer{Timeout: fleetProxyTimeout}
	tr := &http.Transport{
		DisableKeepAlives: true,
		TLSClientConfig:   tlsCfg,
		DialContext: func(dialCtx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(dialCtx, network, dialAddr)
		},
	}

	client := &http.Client{
		Timeout:   fleetProxyTimeout,
		Transport: tr,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	basePath := strings.TrimRight(u.Path, "/")
	return client, tr, scheme + "://" + u.Host + basePath, nil
}

func resolveLANFleetIP(ctx context.Context, host string) (net.IP, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		if !domain.IsLANAddr(addr) {
			return nil, fmt.Errorf("fleet host ip %s rejected by LAN/Tailscale policy", addr.String())
		}
		return net.IP(addr.AsSlice()), nil
	}
	resolved, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve fleet host %q: %w", host, err)
	}
	if len(resolved) == 0 {
		return nil, fmt.Errorf("resolve fleet host %q: no addresses", host)
	}
	var chosen net.IP
	for _, rAddr := range resolved {
		addr, ok := netip.AddrFromSlice(rAddr.IP)
		if !ok {
			return nil, fmt.Errorf("fleet host %q resolved invalid address", host)
		}
		addr = addr.Unmap()
		if !domain.IsLANAddr(addr) {
			return nil, fmt.Errorf("fleet host %q resolved non-LAN IP %s (blocked)", host, addr.String())
		}
		if chosen == nil || (chosen.To4() == nil && addr.Is4()) {
			chosen = net.IP(addr.AsSlice())
		}
	}
	return chosen, nil
}
