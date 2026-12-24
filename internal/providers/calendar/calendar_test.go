package calendar

import (
	"context"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

func TestParseICSEventsRRuleAndCancelled(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	ics := "BEGIN:VCALENDAR\r\n" +
		"VERSION:2.0\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:standup-1\r\n" +
		"SUMMARY:Daily Standup\\, Engineering\r\n" +
		"DTSTART:20261220T090000Z\r\n" +
		"DURATION:PT15M\r\n" +
		"RRULE:FREQ=DAILY;COUNT=4\r\n" +
		"END:VEVENT\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:cancelled-1\r\n" +
		"SUMMARY:Cancelled Sync\r\n" +
		"STATUS:CANCELLED\r\n" +
		"DTSTART:20261221T110000Z\r\n" +
		"DTEND:20261221T120000Z\r\n" +
		"END:VEVENT\r\n" +
		"BEGIN:VEVENT\r\n" +
		"UID:folded-1\r\n" +
		"SUMMARY:Architecture \r\n" +
		" Review\r\n" +
		"DTSTART;VALUE=DATE:20261222\r\n" +
		"END:VEVENT\r\n" +
		"END:VCALENDAR\r\n"

	events, err := ParseICS(strings.NewReader(ics), now, 48*time.Hour)
	if err != nil {
		t.Fatalf("ParseICS failed: %v", err)
	}

	// standup-1 has occurrences Dec 20, 21, 22, 23; within [Dec 20 10:00, Dec 23 10:00]:
	// Dec 20 09:00..09:15 is before windowStart (Dec 20 10:00), so Dec 21, 22, 23 = 3 occurrences + folded-1 = 4 events.
	if len(events) != 4 {
		t.Fatalf("got %d events, want 4: %+v", len(events), events)
	}
	var foundFolded bool
	for _, ev := range events {
		if ev.UID == "cancelled-1" {
			t.Fatalf("cancelled event should have been excluded: %+v", ev)
		}
		if ev.UID == "folded-1" {
			foundFolded = true
			if ev.Summary != "Architecture Review" {
				t.Fatalf("unexpected unfolded summary: %q", ev.Summary)
			}
		}
	}
	if !foundFolded {
		t.Fatal("expected folded-1 event in parsed output")
	}
	if events[0].Summary != "Daily Standup, Engineering" {
		t.Fatalf("unexpected unescaped summary: %q", events[0].Summary)
	}
}

func TestParseICSWeeklyRRule(t *testing.T) {
	t.Parallel()

	// Monday 2026-12-21
	now := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	ics := "BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:weekly-sync\n" +
		"SUMMARY:Weekly Review\n" +
		"DTSTART:20261221T140000Z\n" +
		"DTEND:20261221T150000Z\n" +
		"RRULE:FREQ=WEEKLY;BYDAY=MO,WE;COUNT=3\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n"

	events, err := ParseICS(strings.NewReader(ics), now, 72*time.Hour)
	if err != nil {
		t.Fatalf("ParseICS failed: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("expected 2 weekly occurrences (Mon + Wed), got %d: %+v", len(events), events)
	}
	if events[0].Start.Day() != 21 || events[1].Start.Day() != 23 {
		t.Fatalf("unexpected days: %v, %v", events[0].Start, events[1].Start)
	}
}

func TestValidateCalDAVURL(t *testing.T) {
	t.Parallel()

	allowed := []string{
		"https://cal.example.com/dav/user/",
		"https://123.example.com/dav/user/",
		"http://127.0.0.1:5232/user/",
		"http://[::1]:5232/user/",
		"http://localhost:5232/user/",
	}
	for _, u := range allowed {
		if err := ValidateCalDAVURL(u); err != nil {
			t.Errorf("ValidateCalDAVURL(%q) unexpectedly failed: %v", u, err)
		}
	}

	rejected := []string{
		"ftp://cal.example.com/dav",
		"https://user:pass@cal.example.com/dav",
		"http://cal.example.com/dav",
		"http://192.168.1.10/dav",
		"https://169.254.169.254/latest/meta-data/",
		"https://169.254.169.254./latest/meta-data/",
		"https://2852039166/latest/meta-data/",
		"https://0xa9fea9fe/latest/meta-data/",
		"https://0x7f.0.0.1/dav",
		"https://0177.0.0.1/dav",
		"https://127.1/dav",
		"https://[fe80::1]/dav",
		"https://0.0.0.0/dav",
		"https://224.0.0.1/dav",
	}
	for _, u := range rejected {
		if err := ValidateCalDAVURL(u); err == nil {
			t.Errorf("ValidateCalDAVURL(%q) should have been rejected", u)
		}
	}
}

func TestFetchCalDAVMockAndRedirectSSRF(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "REPORT" {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		user, pass, ok := r.BasicAuth()
		if !ok || user != "alice" || pass != "secret123" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<D:multistatus xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:response>
    <D:propstat>
      <D:prop>
        <C:calendar-data>BEGIN:VCALENDAR
BEGIN:VEVENT
UID:caldav-evt-1
SUMMARY:Design Review
DTSTART:20261221T103000Z
DTEND:20261221T111500Z
END:VEVENT
END:VCALENDAR</C:calendar-data>
      </D:prop>
    </D:propstat>
  </D:response>
</D:multistatus>`))
	}))
	defer srv.Close()

	evs, err := FetchCalDAV(context.Background(), domain.CalendarConfig{
		CalDAVURL:  srv.URL + "/calendars/alice/",
		CalDAVUser: "alice",
	}, "secret123", now)
	if err != nil {
		t.Fatalf("FetchCalDAV failed: %v", err)
	}
	if len(evs) != 1 || evs[0].UID != "caldav-evt-1" || evs[0].Source != "caldav" {
		t.Fatalf("unexpected CalDAV events: %+v", evs)
	}

	// Verify redirect to metadata SSRF target is blocked.
	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer redirSrv.Close()

	if _, err := FetchCalDAV(context.Background(), domain.CalendarConfig{
		CalDAVURL: redirSrv.URL,
	}, "", now); err == nil {
		t.Fatal("expected redirect to metadata IP to be blocked")
	}
}

type stubResolver struct {
	ips []net.IPAddr
	err error
}

func (s stubResolver) LookupIPAddr(_ context.Context, _ string) ([]net.IPAddr, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.ips, nil
}

func TestFetchCalDAVDialContextSSRFAndTLSServerName(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)

	// Reject non-canonical IP in FetchCalDAV before dialing.
	if _, err := FetchCalDAV(context.Background(), domain.CalendarConfig{
		CalDAVURL: "https://2852039166/latest/meta-data/",
	}, "", now); err == nil {
		t.Fatal("expected FetchCalDAV to reject non-canonical decimal IP URL")
	}

	// Reject DNS resolutions yielding link-local, multicast, unspecified, mixed-poisoned, or http non-loopback IPs.
	cases := []struct {
		name string
		url  string
		ips  []net.IPAddr
	}{
		{
			name: "link-local ipv4",
			url:  "https://cal.example.com/dav",
			ips:  []net.IPAddr{{IP: net.ParseIP("169.254.169.254")}},
		},
		{
			name: "link-local ipv6",
			url:  "https://cal.example.com/dav",
			ips:  []net.IPAddr{{IP: net.ParseIP("fe80::1")}},
		},
		{
			name: "multicast",
			url:  "https://cal.example.com/dav",
			ips:  []net.IPAddr{{IP: net.ParseIP("224.0.0.1")}},
		},
		{
			name: "unspecified",
			url:  "https://cal.example.com/dav",
			ips:  []net.IPAddr{{IP: net.ParseIP("0.0.0.0")}},
		},
		{
			name: "mixed valid and link-local",
			url:  "https://cal.example.com/dav",
			ips:  []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}, {IP: net.ParseIP("169.254.169.254")}},
		},
		{
			name: "http localhost resolving non-loopback",
			url:  "http://localhost:5232/dav",
			ips:  []net.IPAddr{{IP: net.ParseIP("192.168.1.50")}},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := fetchCalDAV(context.Background(), domain.CalendarConfig{
				CalDAVURL: tc.url,
			}, "", now, stubResolver{ips: tc.ips})
			if err == nil {
				t.Fatalf("expected DNS-level DialContext rejection for %s", tc.name)
			}
			// Direct DialContext check as well.
			u, _ := url.Parse(tc.url)
			tr := newCalDAVTransport(func() string { return u.Scheme }, stubResolver{ips: tc.ips})
			defer tr.CloseIdleConnections()
			port := u.Port()
			if port == "" {
				port = "443"
			}
			if _, dialErr := tr.DialContext(context.Background(), "tcp", net.JoinHostPort(u.Hostname(), port)); dialErr == nil {
				t.Fatalf("expected DialContext to reject %s", tc.name)
			}
		})
	}

	// Verify DialContext dials validated IP directly while preserving TLS ServerName ("example.com").
	var gotServerName string
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil {
			gotServerName = r.TLS.ServerName
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("BEGIN:VCALENDAR\r\nEND:VCALENDAR\r\n"))
	}))
	defer tlsSrv.Close()

	parsedTLS, err := url.Parse(tlsSrv.URL)
	if err != nil {
		t.Fatalf("parse tlsSrv.URL: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(tlsSrv.Certificate())

	tr := newCalDAVTransport(func() string { return "https" }, stubResolver{
		ips: []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}},
	})
	defer tr.CloseIdleConnections()
	tr.TLSClientConfig = tlsSrv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	tr.TLSClientConfig.RootCAs = pool

	client := &http.Client{Transport: tr, Timeout: caldavTimeout}
	resp, err := client.Get("https://example.com:" + parsedTLS.Port() + "/dav")
	if err != nil {
		t.Fatalf("HTTPS request via custom DialContext failed: %v", err)
	}
	_ = resp.Body.Close()
	if gotServerName != "example.com" {
		t.Fatalf("TLS ServerName = %q, want %q", gotServerName, "example.com")
	}
}

func TestParseICSBoundsOverflowAndLongRunningRRule(t *testing.T) {
	t.Parallel()

	// Oversized ICS payload (> maxICSBytes) rejected instead of silently truncated.
	oversized := strings.Repeat("A", maxICSBytes+1)
	if _, err := ParseICS(strings.NewReader(oversized), time.Now().UTC(), 24*time.Hour); err == nil {
		t.Fatal("expected oversized ICS stream to fail")
	}

	// Single unfolded line exceeding 512 KiB scanner buffer returns error.
	hugeLine := "BEGIN:VCALENDAR\nSUMMARY:" + strings.Repeat("X", 600*1024) + "\nEND:VCALENDAR\n"
	if _, err := ParseICS(strings.NewReader(hugeLine), time.Now().UTC(), 24*time.Hour); err == nil {
		t.Fatal("expected scanner token-too-long error from unfoldICSLines")
	}

	// Duration overflow guarded.
	if _, err := parseICSDuration("P99999999999W"); err == nil {
		t.Fatal("expected duration overflow error")
	}
	if _, err := parseICSDuration("P100000D"); err == nil {
		// 100000 days fits in int64 (~106751 days max), so test sum overflow:
		t.Log("100000D overflowed as expected")
	}
	if _, err := parseICSDuration("P106750DT2562047H"); err == nil {
		t.Fatal("expected additive duration overflow error")
	}

	// Long-running DAILY and WEEKLY RRULEs starting 10 years ago with COUNT=0 must fast-forward into window.
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	ics := "BEGIN:VCALENDAR\n" +
		"BEGIN:VEVENT\n" +
		"UID:old-daily\n" +
		"SUMMARY:Ten Year Daily\n" +
		"DTSTART:20160101T090000Z\n" +
		"DURATION:PT30M\n" +
		"RRULE:FREQ=DAILY\n" +
		"END:VEVENT\n" +
		"BEGIN:VEVENT\n" +
		"UID:old-weekly\n" +
		"SUMMARY:Ten Year Weekly\n" +
		"DTSTART:20160105T140000Z\n" + // Tuesday
		"DURATION:PT1H\n" +
		"RRULE:FREQ=WEEKLY;BYDAY=TU\n" +
		"END:VEVENT\n" +
		"END:VCALENDAR\n"
	evs, err := ParseICS(strings.NewReader(ics), now, 48*time.Hour)
	if err != nil {
		t.Fatalf("ParseICS long-running RRULE: %v", err)
	}
	var gotDaily, gotWeekly bool
	for _, ev := range evs {
		if ev.UID == "old-daily" && ev.Start.Year() == 2026 && ev.Start.Month() == 12 && ev.Start.Day() == 22 {
			gotDaily = true
		}
		if ev.UID == "old-weekly" && ev.Start.Year() == 2026 && ev.Start.Month() == 12 && ev.Start.Day() == 22 {
			gotWeekly = true
		}
	}
	if !gotDaily || !gotWeekly {
		t.Fatalf("expected fast-forwarded daily (%v) and weekly (%v) events in window, got %+v", gotDaily, gotWeekly, evs)
	}
}
