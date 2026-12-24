package calendar

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
)

const (
	maxICSBytes          = 4 << 20 // 4 MiB cap
	maxCalDAVRedirects   = 5
	maxExpandedRRuleIter = 1000
	defaultHorizon       = 48 * time.Hour
	caldavTimeout        = 4 * time.Second
)

// ValidateCalDAVURL validates CalDAV target URLs for SSRF safety.
// It permits https:// (non-restricted IPs) and http:// only for loopback hosts,
// rejects embedded userinfo, link-local metadata (169.254.0.0/16, fe80::/10), multicast, and unspecified IPs.
func ValidateCalDAVURL(raw string) error {
	return domain.ValidateCalDAVURLString(raw)
}

// ParseICS parses an RFC 5545 iCalendar stream and returns non-cancelled events
// overlapping [now-24h, now+horizon], with bounded RRULE expansion for DAILY/WEEKLY recurrences.
func ParseICS(r io.Reader, now time.Time, horizon time.Duration) ([]domain.CalendarEvent, error) {
	if r == nil {
		return nil, errors.New("ics reader is nil")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if horizon <= 0 {
		horizon = defaultHorizon
	}

	raw, err := io.ReadAll(io.LimitReader(r, maxICSBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read ics: %w", err)
	}
	if len(raw) > maxICSBytes {
		return nil, fmt.Errorf("ics payload exceeds max %d bytes", maxICSBytes)
	}

	lines, err := unfoldICSLines(string(raw))
	if err != nil {
		return nil, fmt.Errorf("unfold ics lines: %w", err)
	}
	windowStart := now.Add(-24 * time.Hour)
	windowEnd := now.Add(horizon)

	type rawVEvent struct {
		uid      string
		summary  string
		status   string
		dtStart  string
		dtStartP map[string]string
		dtEnd    string
		dtEndP   map[string]string
		duration string
		rrule    string
	}

	var events []domain.CalendarEvent
	var cur *rawVEvent

	for _, line := range lines {
		upper := strings.ToUpper(strings.TrimSpace(line))
		if upper == "BEGIN:VEVENT" {
			cur = &rawVEvent{}
			continue
		}
		if upper == "END:VEVENT" {
			if cur != nil {
				expanded := expandVEvent(cur.uid, cur.summary, cur.status, cur.dtStart, cur.dtStartP, cur.dtEnd, cur.dtEndP, cur.duration, cur.rrule, now.Location(), windowStart, windowEnd)
				events = append(events, expanded...)
			}
			cur = nil
			continue
		}
		if cur == nil {
			continue
		}

		name, params, val, ok := parseICSProperty(line)
		if !ok {
			continue
		}
		switch name {
		case "UID":
			cur.uid = strings.TrimSpace(val)
		case "SUMMARY":
			cur.summary = unescapeICSText(val)
		case "STATUS":
			cur.status = strings.ToUpper(strings.TrimSpace(val))
		case "DTSTART":
			cur.dtStart = strings.TrimSpace(val)
			cur.dtStartP = params
		case "DTEND":
			cur.dtEnd = strings.TrimSpace(val)
			cur.dtEndP = params
		case "DURATION":
			cur.duration = strings.TrimSpace(val)
		case "RRULE":
			cur.rrule = strings.TrimSpace(val)
		}
	}

	sort.Slice(events, func(i, j int) bool {
		if !events[i].Start.Equal(events[j].Start) {
			return events[i].Start.Before(events[j].Start)
		}
		return events[i].UID < events[j].UID
	})
	return events, nil
}

type ipAddrResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// FetchCalDAV queries an opt-in CalDAV calendar via HTTP REPORT (calendar-query) over [now, now+48h].
// Credentials are sent only over https:// or explicit loopback hosts and are never logged.
func FetchCalDAV(ctx context.Context, cfg domain.CalendarConfig, password string, now time.Time) ([]domain.CalendarEvent, error) {
	return fetchCalDAV(ctx, cfg, password, now, net.DefaultResolver)
}

func fetchCalDAV(ctx context.Context, cfg domain.CalendarConfig, password string, now time.Time, resolver ipAddrResolver) ([]domain.CalendarEvent, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	target := strings.TrimSpace(cfg.CalDAVURL)
	if target == "" {
		return nil, errors.New("caldavUrl is empty")
	}
	if err := ValidateCalDAVURL(target); err != nil {
		return nil, err
	}

	u, err := url.Parse(target)
	if err != nil {
		return nil, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, caldavTimeout)
	defer cancel()

	startUTC := now.UTC().Format("20060102T150405Z")
	endUTC := now.UTC().Add(defaultHorizon).Format("20060102T150405Z")
	bodyXML := fmt.Sprintf(`<?xml version="1.0" encoding="utf-8" ?>
<C:calendar-query xmlns:D="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav">
  <D:prop>
    <D:getetag/>
    <C:calendar-data/>
  </D:prop>
  <C:filter>
    <C:comp-filter name="VCALENDAR">
      <C:comp-filter name="VEVENT">
        <C:time-range start="%s" end="%s"/>
      </C:comp-filter>
    </C:comp-filter>
  </C:filter>
</C:calendar-query>`, startUTC, endUTC)

	req, err := http.NewRequestWithContext(reqCtx, "REPORT", u.String(), strings.NewReader(bodyXML))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/xml; charset=utf-8")
	req.Header.Set("Depth", "1")
	if cfg.CalDAVUser != "" || password != "" {
		// ValidateCalDAVURL guarantees scheme is https or loopback http.
		req.SetBasicAuth(cfg.CalDAVUser, password)
	}

	var schemeMu sync.Mutex
	currentScheme := strings.ToLower(u.Scheme)
	getScheme := func() string {
		schemeMu.Lock()
		defer schemeMu.Unlock()
		return currentScheme
	}
	setScheme := func(s string) {
		schemeMu.Lock()
		defer schemeMu.Unlock()
		currentScheme = strings.ToLower(s)
	}

	transport := newCalDAVTransport(getScheme, resolver)
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Timeout:   caldavTimeout,
		Transport: transport,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= maxCalDAVRedirects {
				return errors.New("too many caldav redirects")
			}
			if err := ValidateCalDAVURL(r.URL.String()); err != nil {
				return fmt.Errorf("caldav redirect blocked: %w", err)
			}
			setScheme(r.URL.Scheme)
			return nil
		},
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("caldav REPORT returned HTTP %d", resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxICSBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read caldav response: %w", err)
	}
	if len(raw) > maxICSBytes {
		return nil, fmt.Errorf("caldav response exceeds max %d bytes", maxICSBytes)
	}

	trimmed := bytes.TrimSpace(raw)
	if bytes.HasPrefix(trimmed, []byte("BEGIN:VCALENDAR")) {
		evs, err := ParseICS(bytes.NewReader(trimmed), now, defaultHorizon)
		if err != nil {
			return nil, err
		}
		for i := range evs {
			evs[i].Source = "caldav"
		}
		return evs, nil
	}

	calendars, err := extractCalendarDataFromXML(trimmed)
	if err != nil {
		return nil, fmt.Errorf("parse caldav xml: %w", err)
	}

	var all []domain.CalendarEvent
	seen := make(map[string]bool)
	for _, cal := range calendars {
		evs, err := ParseICS(strings.NewReader(cal), now, defaultHorizon)
		if err != nil {
			continue
		}
		for _, ev := range evs {
			ev.Source = "caldav"
			key := ev.UID + "|" + ev.Start.UTC().Format(time.RFC3339)
			if seen[key] {
				continue
			}
			seen[key] = true
			all = append(all, ev)
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].Start.Equal(all[j].Start) {
			return all[i].Start.Before(all[j].Start)
		}
		return all[i].UID < all[j].UID
	})
	return all, nil
}

func newCalDAVTransport(getScheme func() string, resolver ipAddrResolver) *http.Transport {
	if resolver == nil {
		resolver = net.DefaultResolver
	}
	dialer := &net.Dialer{Timeout: caldavTimeout}
	return &http.Transport{
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: caldavTimeout,
		DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("caldav invalid dial addr %q: %w", addr, err)
			}
			scheme := "https"
			if getScheme != nil {
				if s := strings.ToLower(strings.TrimSpace(getScheme())); s != "" {
					scheme = s
				}
			}
			if ip, err := netip.ParseAddr(host); err == nil {
				if err := validateCalDAVIP(ip, scheme); err != nil {
					return nil, err
				}
				return dialer.DialContext(dctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			}

			ips, err := resolver.LookupIPAddr(dctx, host)
			if err != nil {
				return nil, fmt.Errorf("resolve caldav host %q: %w", host, err)
			}
			if len(ips) == 0 {
				return nil, fmt.Errorf("resolve caldav host %q: no addresses returned", host)
			}
			validated := make([]netip.Addr, 0, len(ips))
			for _, ipAddr := range ips {
				ip, ok := netip.AddrFromSlice(ipAddr.IP)
				if !ok {
					return nil, fmt.Errorf("caldav host %q resolved invalid address", host)
				}
				ip = ip.Unmap()
				if err := validateCalDAVIP(ip, scheme); err != nil {
					return nil, fmt.Errorf("caldav host %q resolved disallowed IP %s: %w", host, ip.String(), err)
				}
				validated = append(validated, ip)
			}

			ordered := make([]netip.Addr, 0, len(validated))
			for _, ip := range validated {
				if ip.Is4() {
					ordered = append(ordered, ip)
				}
			}
			for _, ip := range validated {
				if !ip.Is4() {
					ordered = append(ordered, ip)
				}
			}

			var lastErr error
			for _, ip := range ordered {
				conn, err := dialer.DialContext(dctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
				if dctx.Err() != nil {
					break
				}
			}
			return nil, lastErr
		},
	}
}

func validateCalDAVIP(addr netip.Addr, scheme string) error {
	addr = addr.Unmap()
	if !addr.IsValid() {
		return errors.New("caldav ip is invalid")
	}
	if addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return fmt.Errorf("caldavUrl ip %s is disallowed", addr.String())
	}
	if scheme == "http" && !addr.IsLoopback() {
		return errors.New("caldavUrl over plain http is only permitted for loopback hosts")
	}
	return nil
}

func extractCalendarDataFromXML(data []byte) ([]string, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var out []string
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if strings.EqualFold(se.Name.Local, "calendar-data") {
			var content string
			if err := dec.DecodeElement(&content, &se); err != nil {
				return nil, err
			}
			if strings.TrimSpace(content) != "" {
				out = append(out, content)
			}
		}
	}
	return out, nil
}

func unfoldICSLines(raw string) ([]string, error) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	scanner := bufio.NewScanner(strings.NewReader(normalized))
	scanner.Buffer(make([]byte, 0, 16*1024), 512*1024)

	var lines []string
	for scanner.Scan() {
		line := scanner.Text()
		if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') && len(lines) > 0 {
			lines[len(lines)-1] += line[1:]
			continue
		}
		lines = append(lines, line)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return lines, nil
}

func parseICSProperty(line string) (name string, params map[string]string, value string, ok bool) {
	colon := indexUnquotedColon(line)
	if colon <= 0 {
		return "", nil, "", false
	}
	head := line[:colon]
	value = line[colon+1:]

	parts := splitUnquotedSemicolon(head)
	if len(parts) == 0 {
		return "", nil, "", false
	}
	name = strings.ToUpper(strings.TrimSpace(parts[0]))
	if name == "" {
		return "", nil, "", false
	}
	if len(parts) > 1 {
		params = make(map[string]string, len(parts)-1)
		for _, p := range parts[1:] {
			eq := strings.IndexByte(p, '=')
			if eq <= 0 {
				continue
			}
			k := strings.ToUpper(strings.TrimSpace(p[:eq]))
			v := strings.Trim(strings.TrimSpace(p[eq+1:]), `"`)
			params[k] = v
		}
	}
	return name, params, value, true
}

func indexUnquotedColon(s string) int {
	inQuotes := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			inQuotes = !inQuotes
		case ':':
			if !inQuotes {
				return i
			}
		}
	}
	return -1
}

func splitUnquotedSemicolon(s string) []string {
	var parts []string
	inQuotes := false
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			inQuotes = !inQuotes
		case ';':
			if !inQuotes {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, s[start:])
	return parts
}

func unescapeICSText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case 'n', 'N':
				b.WriteByte('\n')
				i++
				continue
			case '\\', ',', ';':
				b.WriteByte(s[i+1])
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func parseICSTime(val string, params map[string]string, defaultLoc *time.Location) (t time.Time, allDay bool, err error) {
	if defaultLoc == nil {
		defaultLoc = time.UTC
	}
	val = strings.TrimSpace(val)
	if val == "" {
		return time.Time{}, false, errors.New("empty ics time")
	}

	loc := defaultLoc
	if params != nil {
		if tz := strings.TrimSpace(params["TZID"]); tz != "" {
			if loaded, lErr := time.LoadLocation(tz); lErr == nil {
				loc = loaded
			}
		}
	}

	isDateParam := params != nil && strings.EqualFold(params["VALUE"], "DATE")
	if isDateParam || (len(val) == 8 && !strings.ContainsRune(val, 'T')) {
		parsed, err := time.ParseInLocation("20060102", val, loc)
		if err != nil {
			return time.Time{}, false, err
		}
		return parsed, true, nil
	}
	if strings.HasSuffix(val, "Z") {
		parsed, err := time.Parse("20060102T150405Z", val)
		if err != nil {
			return time.Time{}, false, err
		}
		return parsed.UTC(), false, nil
	}
	parsed, err := time.ParseInLocation("20060102T150405", val, loc)
	if err != nil {
		return time.Time{}, false, err
	}
	return parsed, false, nil
}

func safeAddDuration(total time.Duration, n int64, unit time.Duration) (time.Duration, error) {
	if n < 0 || unit <= 0 {
		return 0, errors.New("duration overflow or invalid unit")
	}
	if n > int64(math.MaxInt64/unit) {
		return 0, errors.New("duration overflows int64")
	}
	add := time.Duration(n) * unit
	if total > math.MaxInt64-add {
		return 0, errors.New("duration overflows int64")
	}
	return total + add, nil
}

func parseICSDuration(raw string) (time.Duration, error) {
	s := strings.ToUpper(strings.TrimSpace(raw))
	if s == "" {
		return 0, errors.New("empty duration")
	}
	sign := 1
	if strings.HasPrefix(s, "-") {
		sign = -1
		s = s[1:]
	} else if strings.HasPrefix(s, "+") {
		s = s[1:]
	}
	if !strings.HasPrefix(s, "P") {
		return 0, fmt.Errorf("invalid duration %q", raw)
	}
	s = s[1:]
	inTime := false
	var total time.Duration
	numStart := -1
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == 'T' {
			inTime = true
			numStart = -1
			continue
		}
		if c >= '0' && c <= '9' {
			if numStart < 0 {
				numStart = i
			}
			continue
		}
		if numStart < 0 {
			return 0, fmt.Errorf("invalid duration unit in %q", raw)
		}
		n, err := strconv.ParseInt(s[numStart:i], 10, 64)
		if err != nil {
			return 0, err
		}
		numStart = -1
		var unit time.Duration
		switch c {
		case 'W':
			unit = 7 * 24 * time.Hour
		case 'D':
			unit = 24 * time.Hour
		case 'H':
			if !inTime {
				return 0, fmt.Errorf("H outside time section in %q", raw)
			}
			unit = time.Hour
		case 'M':
			if !inTime {
				return 0, fmt.Errorf("M outside time section in %q", raw)
			}
			unit = time.Minute
		case 'S':
			if !inTime {
				return 0, fmt.Errorf("S outside time section in %q", raw)
			}
			unit = time.Second
		default:
			return 0, fmt.Errorf("unsupported duration designator %q", c)
		}
		total, err = safeAddDuration(total, n, unit)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q: %w", raw, err)
		}
	}
	if sign < 0 {
		total = -total
	}
	return total, nil
}

func expandVEvent(
	uid, summary, status, dtStart string, dtStartP map[string]string,
	dtEnd string, dtEndP map[string]string, durationRaw, rruleRaw string,
	loc *time.Location, windowStart, windowEnd time.Time,
) []domain.CalendarEvent {
	if status == "CANCELLED" || dtStart == "" {
		return nil
	}
	start, allDay, err := parseICSTime(dtStart, dtStartP, loc)
	if err != nil {
		return nil
	}

	var dur time.Duration
	if dtEnd != "" {
		if end, _, err := parseICSTime(dtEnd, dtEndP, loc); err == nil && !end.Before(start) {
			dur = end.Sub(start)
		}
	} else if durationRaw != "" {
		if d, err := parseICSDuration(durationRaw); err == nil && d > 0 {
			dur = d
		}
	}
	if dur == 0 {
		if allDay {
			dur = 24 * time.Hour
		} else {
			dur = 30 * time.Minute
		}
	}

	if rruleRaw == "" {
		end := start.Add(dur)
		if !end.Before(windowStart) && !start.After(windowEnd) {
			return []domain.CalendarEvent{{
				UID:     uid,
				Summary: summary,
				Start:   start,
				End:     end,
				Source:  "ics",
			}}
		}
		return nil
	}

	return expandRRule(uid, summary, start, dur, rruleRaw, loc, windowStart, windowEnd)
}

func expandRRule(
	uid, summary string, start time.Time, dur time.Duration, rruleRaw string,
	loc *time.Location, windowStart, windowEnd time.Time,
) []domain.CalendarEvent {
	parts := strings.Split(strings.ToUpper(rruleRaw), ";")
	var freq string
	interval := 1
	count := 0
	var until time.Time
	var hasUntil bool
	var byDay []time.Weekday

	for _, p := range parts {
		kv := strings.SplitN(p, "=", 2)
		if len(kv) != 2 {
			continue
		}
		k, v := strings.TrimSpace(kv[0]), strings.TrimSpace(kv[1])
		switch k {
		case "FREQ":
			freq = v
		case "INTERVAL":
			if n, err := strconv.Atoi(v); err == nil && n >= 1 {
				interval = n
			}
		case "COUNT":
			if n, err := strconv.Atoi(v); err == nil && n >= 1 {
				count = n
			}
		case "UNTIL":
			if u, uAllDay, err := parseICSTime(v, nil, loc); err == nil {
				if uAllDay {
					u = u.Add(24*time.Hour - time.Nanosecond)
				}
				until = u
				hasUntil = true
			}
		case "BYDAY":
			for _, d := range strings.Split(v, ",") {
				if wd, ok := parseICSWeekday(d); ok {
					byDay = append(byDay, wd)
				}
			}
		}
	}

	if freq != "DAILY" && freq != "WEEKLY" {
		end := start.Add(dur)
		if !end.Before(windowStart) && !start.After(windowEnd) {
			return []domain.CalendarEvent{{
				UID:     uid,
				Summary: summary,
				Start:   start,
				End:     end,
				Source:  "ics",
			}}
		}
		return nil
	}

	var out []domain.CalendarEvent
	if freq == "DAILY" {
		cur := start
		if count == 0 && cur.Before(windowStart) {
			step := int64(interval)
			for cur.Before(windowStart) {
				gapDays := int64(windowStart.Sub(cur) / (24 * time.Hour))
				if gapDays <= step {
					break
				}
				// Subtract one interval as a DST and multi-hour duration safety margin.
				skip := (gapDays / step) - 1
				if skip <= 0 {
					break
				}
				if skip > math.MaxInt32/step {
					return nil
				}
				next := cur.AddDate(0, 0, int(skip*step))
				if !next.After(cur) {
					break
				}
				cur = next
			}
		}
		for i := 0; i < maxExpandedRRuleIter; i++ {
			if count > 0 && i >= count {
				break
			}
			if hasUntil && cur.After(until) {
				break
			}
			if cur.After(windowEnd) {
				break
			}
			end := cur.Add(dur)
			if !end.Before(windowStart) && !cur.After(windowEnd) {
				out = append(out, domain.CalendarEvent{
					UID:     uid,
					Summary: summary,
					Start:   cur,
					End:     end,
					Source:  "ics",
				})
			}
			cur = cur.AddDate(0, 0, interval)
		}
		return out
	}

	// FREQ=WEEKLY
	if len(byDay) == 0 {
		byDay = []time.Weekday{start.Weekday()}
	}
	daySet := make(map[time.Weekday]bool, len(byDay))
	for _, wd := range byDay {
		daySet[wd] = true
	}

	// Walk week-by-week starting from the Sunday-aligned week of start, advancing by interval weeks.
	emitted := 0
	weekStart := start.AddDate(0, 0, -int(start.Weekday()))
	if count == 0 && weekStart.Before(windowStart) {
		step := int64(interval)
		for weekStart.Before(windowStart) {
			gapWeeks := int64(windowStart.Sub(weekStart) / (7 * 24 * time.Hour))
			if gapWeeks <= step {
				break
			}
			// Subtract one interval week as a DST and multi-day duration safety margin.
			skip := (gapWeeks / step) - 1
			if skip <= 0 {
				break
			}
			if skip > (math.MaxInt32/7)/step {
				return nil
			}
			next := weekStart.AddDate(0, 0, int(skip*step)*7)
			if !next.After(weekStart) {
				break
			}
			weekStart = next
		}
	}
	for w := 0; w < maxExpandedRRuleIter; w++ {
		if weekStart.After(windowEnd) {
			break
		}
		for offset := 0; offset < 7; offset++ {
			occ := weekStart.AddDate(0, 0, offset)
			if occ.Before(start) {
				continue
			}
			if !daySet[occ.Weekday()] {
				continue
			}
			if count > 0 && emitted >= count {
				return out
			}
			if hasUntil && occ.After(until) {
				return out
			}
			if occ.After(windowEnd) {
				return out
			}
			emitted++
			end := occ.Add(dur)
			if !end.Before(windowStart) && !occ.After(windowEnd) {
				out = append(out, domain.CalendarEvent{
					UID:     uid,
					Summary: summary,
					Start:   occ,
					End:     end,
					Source:  "ics",
				})
			}
		}
		weekStart = weekStart.AddDate(0, 0, 7*interval)
	}
	return out
}

func parseICSWeekday(code string) (time.Weekday, bool) {
	code = strings.TrimSpace(code)
	if len(code) > 2 {
		code = code[len(code)-2:]
	}
	switch code {
	case "SU":
		return time.Sunday, true
	case "MO":
		return time.Monday, true
	case "TU":
		return time.Tuesday, true
	case "WE":
		return time.Wednesday, true
	case "TH":
		return time.Thursday, true
	case "FR":
		return time.Friday, true
	case "SA":
		return time.Saturday, true
	default:
		return time.Sunday, false
	}
}
