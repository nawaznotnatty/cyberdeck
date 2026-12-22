package streamdeck

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/nawaznotnatty/cyberdeck/internal/domain"
	"github.com/nawaznotnatty/cyberdeck/internal/infra/fsutil"
)

const (
	// MaxArchiveBytes caps uploaded Marketplace .streamDeckProfile / .streamDeckPlugin archives at 25 MiB.
	MaxArchiveBytes = 25 << 20
	// MaxArchiveEntries caps total zip entries at 512.
	MaxArchiveEntries = 512
	// MaxEntryBytes caps any single uncompressed zip entry at 5 MiB.
	MaxEntryBytes = 5 << 20
	// MaxUncompressedBytes caps total uncompressed bytes across the archive at 32 MiB.
	MaxUncompressedBytes = 32 << 20
)

// ErrOverwriteConfirmRequired is returned when mode=replace is requested without ConfirmOverwrite=true.
var ErrOverwriteConfirmRequired = errors.New("confirmOverwrite is required for replace mode")

// ImportMode controls how an imported Stream Deck pack is applied to a Deck.
type ImportMode string

const (
	ImportModeMerge   ImportMode = "merge"
	ImportModeReplace ImportMode = "replace"
)

// ImportOptions configures Marketplace archive parsing, icon extraction, and deck application.
type ImportOptions struct {
	Mode             ImportMode
	ConfirmOverwrite bool
	StateDir         string
}

// ImportReport summarizes what was imported and any non-fatal warnings (e.g. skipped executables).
type ImportReport struct {
	Kind          string   `json:"kind"` // "profile" | "plugin"
	Name          string   `json:"name"`
	PackSlug      string   `json:"packSlug"`
	PagesAdded    int      `json:"pagesAdded"`
	WidgetsAdded  int      `json:"widgetsAdded"`
	IconsImported int      `json:"iconsImported"`
	Warnings      []string `json:"warnings"`
}

var disallowedExecutableExts = map[string]bool{
	".exe":   true,
	".dll":   true,
	".so":    true,
	".dylib": true,
	".py":    true,
	".js":    true,
	".mjs":   true,
	".cjs":   true,
	".sh":    true,
	".bat":   true,
	".cmd":   true,
	".ps1":   true,
	".html":  true,
	".htm":   true,
	".vbs":   true,
	".jar":   true,
}

var allowedIconExts = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".svg":  true,
}

type archiveEntry struct {
	name string
	data []byte
}

// ParsedMarketplacePack holds a validated, parsed Marketplace archive ready to write
// extracted icons and apply against a live Deck without holding a stale deck snapshot.
type ParsedMarketplacePack struct {
	kind     string
	name     string
	packSlug string
	pages    []domain.Page
	iconPlan []plannedIcon
}

type plannedIcon struct {
	zipName  string
	fileName string
	data     []byte
}

// ImportMarketplaceArchive validates and imports a .streamDeckProfile or .streamDeckPlugin zip
// archive into baseDeck using pure-Go zip/JSON parsing without executing any plugin code.
func ImportMarketplaceArchive(baseDeck domain.Deck, archiveBytes []byte, opts ImportOptions) (domain.Deck, ImportReport, error) {
	pack, report, err := ParseMarketplaceArchive(archiveBytes, opts)
	if err != nil {
		return domain.Deck{}, ImportReport{}, err
	}
	if err := pack.WriteIcons(opts.StateDir); err != nil {
		return domain.Deck{}, ImportReport{}, err
	}
	result, err := pack.Apply(baseDeck, opts.Mode)
	if err != nil {
		return domain.Deck{}, ImportReport{}, err
	}
	return result, report, nil
}

// ParseMarketplaceArchive validates a .streamDeckProfile or .streamDeckPlugin zip archive,
// detects pack type, builds imported pages and a deterministic icon write plan without
// mutating disk or applying against a Deck yet.
func ParseMarketplaceArchive(archiveBytes []byte, opts ImportOptions) (*ParsedMarketplacePack, ImportReport, error) {
	mode := opts.Mode
	if mode == "" {
		mode = ImportModeMerge
	}
	if mode != ImportModeMerge && mode != ImportModeReplace {
		return nil, ImportReport{}, fmt.Errorf("invalid import mode %q", mode)
	}
	if mode == ImportModeReplace && !opts.ConfirmOverwrite {
		return nil, ImportReport{}, ErrOverwriteConfirmRequired
	}
	if len(archiveBytes) == 0 {
		return nil, ImportReport{}, errors.New("empty archive")
	}
	if int64(len(archiveBytes)) > MaxArchiveBytes {
		return nil, ImportReport{}, fmt.Errorf("archive size %d exceeds max %d bytes", len(archiveBytes), MaxArchiveBytes)
	}

	zr, err := zip.NewReader(bytes.NewReader(archiveBytes), int64(len(archiveBytes)))
	if err != nil {
		return nil, ImportReport{}, fmt.Errorf("open zip archive: %w", err)
	}
	if len(zr.File) > MaxArchiveEntries {
		return nil, ImportReport{}, fmt.Errorf("archive entry count %d exceeds max %d", len(zr.File), MaxArchiveEntries)
	}

	report := ImportReport{
		Warnings: []string{},
	}

	entries := make(map[string][]byte)
	var iconEntries []archiveEntry
	var totalUncompressed int64

	for _, f := range zr.File {
		if err := validateZipEntry(f); err != nil {
			return nil, ImportReport{}, err
		}
		if f.FileInfo().IsDir() {
			continue
		}
		if f.UncompressedSize64 > MaxEntryBytes {
			return nil, ImportReport{}, fmt.Errorf("archive entry %q exceeds max entry size %d bytes", f.Name, MaxEntryBytes)
		}

		rc, err := f.Open()
		if err != nil {
			return nil, ImportReport{}, fmt.Errorf("open entry %q: %w", f.Name, err)
		}
		data, readErr := io.ReadAll(io.LimitReader(rc, MaxEntryBytes+1))
		_ = rc.Close()
		if readErr != nil {
			return nil, ImportReport{}, fmt.Errorf("read entry %q: %w", f.Name, readErr)
		}
		if len(data) > MaxEntryBytes {
			return nil, ImportReport{}, fmt.Errorf("archive entry %q exceeds max entry size %d bytes", f.Name, MaxEntryBytes)
		}
		totalUncompressed += int64(len(data))
		if totalUncompressed > MaxUncompressedBytes {
			return nil, ImportReport{}, fmt.Errorf("total uncompressed archive size exceeds max %d bytes", MaxUncompressedBytes)
		}

		ext := strings.ToLower(path.Ext(f.Name))
		if disallowedExecutableExts[ext] {
			report.Warnings = append(report.Warnings, fmt.Sprintf("ignored executable/script payload: %s", f.Name))
			continue
		}

		entries[f.Name] = data
		if allowedIconExts[ext] && len(data) > 0 {
			if err := validateIconBytes(ext, data); err != nil {
				return nil, ImportReport{}, fmt.Errorf("unsafe or invalid icon %q: %w", f.Name, err)
			}
			iconEntries = append(iconEntries, archiveEntry{name: f.Name, data: data})
		}
	}

	kind, packName, err := detectPackType(entries)
	if err != nil {
		return nil, ImportReport{}, err
	}
	report.Kind = kind
	report.Name = packName
	packSlug := sanitizePackSlug(packName)
	report.PackSlug = packSlug

	iconPlan, iconMap := planPackIcons(packSlug, iconEntries)
	report.IconsImported = len(iconPlan)

	var importedPages []domain.Page
	switch kind {
	case "profile":
		importedPages, err = parseProfilePages(entries, iconMap, packSlug)
	case "plugin":
		importedPages, err = parsePluginPages(entries, iconMap, packSlug)
	default:
		err = errors.New("unsupported pack kind")
	}
	if err != nil {
		return nil, ImportReport{}, err
	}
	if len(importedPages) == 0 {
		return nil, ImportReport{}, errors.New("imported pack produced zero pages")
	}

	widgetsAdded := 0
	for _, p := range importedPages {
		widgetsAdded += len(p.Widgets)
	}
	report.PagesAdded = len(importedPages)
	report.WidgetsAdded = widgetsAdded

	return &ParsedMarketplacePack{
		kind:     kind,
		name:     packName,
		packSlug: packSlug,
		pages:    importedPages,
		iconPlan: iconPlan,
	}, report, nil
}

// WriteIcons atomically writes all planned pack icons into <stateDir>/icons/<packSlug>.
func (p *ParsedMarketplacePack) WriteIcons(stateDir string) error {
	if p == nil {
		return errors.New("parsed marketplace pack is nil")
	}
	if len(p.iconPlan) == 0 || strings.TrimSpace(stateDir) == "" {
		return nil
	}
	sandbox := fsutil.NewSandboxDir(filepath.Join(stateDir, "icons", p.packSlug))
	for _, item := range p.iconPlan {
		if _, _, err := sandbox.WriteAtomic(item.fileName, item.data, 0o600); err != nil {
			return fmt.Errorf("write icon %q: %w", item.zipName, err)
		}
	}
	return nil
}

// Apply merges or replaces the parsed pack pages onto baseDeck and validates the result.
func (p *ParsedMarketplacePack) Apply(baseDeck domain.Deck, mode ImportMode) (domain.Deck, error) {
	if p == nil || len(p.pages) == 0 {
		return domain.Deck{}, errors.New("parsed marketplace pack has no pages")
	}
	if mode == "" {
		mode = ImportModeMerge
	}
	if mode != ImportModeMerge && mode != ImportModeReplace {
		return domain.Deck{}, fmt.Errorf("invalid import mode %q", mode)
	}

	pages := clonePages(p.pages)
	var result domain.Deck
	if mode == ImportModeMerge {
		base := ensureValidBaseDeck(baseDeck, p.name)
		tpl := domain.Deck{
			Version: 1,
			Name:    p.name,
			Columns: 6,
			Rows:    4,
			Pages:   pages,
		}
		result = domain.MergeDeckWithTemplate(base, tpl)
	} else {
		result = buildReplacedDeck(baseDeck, p.name, pages)
	}

	if err := result.Validate(); err != nil {
		return domain.Deck{}, fmt.Errorf("validate resulting deck: %w", err)
	}
	return result, nil
}

func validateIconBytes(ext string, data []byte) error {
	switch ext {
	case ".png":
		if len(data) < 8 || !bytes.HasPrefix(data, []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}) {
			return errors.New("invalid PNG magic bytes")
		}
		return nil
	case ".jpg", ".jpeg":
		if len(data) < 3 || data[0] != 0xFF || data[1] != 0xD8 || data[2] != 0xFF {
			return errors.New("invalid JPEG magic bytes")
		}
		return nil
	case ".svg":
		return validateSVG(data)
	default:
		return fmt.Errorf("unsupported icon extension %q", ext)
	}
}

func validateSVG(data []byte) error {
	lowerRaw := strings.ToLower(string(data))
	if strings.Contains(lowerRaw, "<!doctype") || strings.Contains(lowerRaw, "<!entity") {
		return errors.New("SVG DTD/ENTITY declarations are disallowed")
	}

	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	sawSVG := false

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("malformed SVG XML: %w", err)
		}
		switch t := tok.(type) {
		case xml.Directive:
			return errors.New("SVG XML directives are disallowed")
		case xml.StartElement:
			tag := strings.ToLower(t.Name.Local)
			switch tag {
			case "svg":
				sawSVG = true
			case "script", "foreignobject", "iframe", "object", "embed":
				return fmt.Errorf("disallowed SVG element <%s>", t.Name.Local)
			}
			for _, attr := range t.Attr {
				attrName := strings.ToLower(attr.Name.Local)
				if strings.HasPrefix(attrName, "on") {
					return fmt.Errorf("disallowed SVG event attribute %q", attr.Name.Local)
				}
				val := strings.TrimSpace(attr.Value)
				compact := stripASCIIWhitespaceAndControl(strings.ToLower(val))
				if attrName == "href" && val != "" && !strings.HasPrefix(val, "#") {
					return fmt.Errorf("disallowed non-fragment SVG href %q", val)
				}
				if strings.Contains(compact, "javascript:") || strings.Contains(compact, "vbscript:") || strings.Contains(compact, "data:") {
					return fmt.Errorf("disallowed URI scheme in SVG attribute %q", attr.Name.Local)
				}
				if attrName == "style" && hasNonFragmentCSSURL(compact) {
					return errors.New("disallowed non-fragment url() in SVG style attribute")
				}
			}
		}
	}
	if !sawSVG {
		return errors.New("SVG root element missing")
	}
	return nil
}

func stripASCIIWhitespaceAndControl(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] <= 0x20 || s[i] == 0x7F {
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func hasNonFragmentCSSURL(compactLower string) bool {
	rest := compactLower
	for {
		idx := strings.Index(rest, "url(")
		if idx < 0 {
			return false
		}
		after := strings.TrimLeft(rest[idx+4:], `"'`)
		if !strings.HasPrefix(after, "#") {
			return true
		}
		rest = rest[idx+4:]
	}
}

func validateZipEntry(f *zip.File) error {
	name := f.Name
	if name == "" {
		return errors.New("empty zip entry name rejected")
	}
	if strings.ContainsRune(name, '\x00') {
		return fmt.Errorf("zip entry %q contains NUL byte", name)
	}
	if strings.ContainsRune(name, '\\') {
		return fmt.Errorf("zip entry %q contains backslash", name)
	}
	if strings.HasPrefix(name, "/") {
		return fmt.Errorf("absolute zip entry path %q rejected", name)
	}
	if len(name) >= 2 && name[1] == ':' {
		return fmt.Errorf("drive-prefixed zip entry path %q rejected", name)
	}
	if f.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("symlink zip entry %q rejected", name)
	}
	trimmed := strings.TrimSuffix(name, "/")
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("path traversal segment in zip entry %q rejected", name)
		}
	}
	return nil
}

func sanitizePackSlug(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
		if b.Len() >= 48 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		slug = "streamdeck-pack"
	}
	if clean, err := fsutil.SanitizeName(slug, 64); err == nil {
		return clean
	}
	return "streamdeck-pack"
}

const maxIconStemBytes = 48

func planPackIcons(packSlug string, icons []archiveEntry) ([]plannedIcon, map[string]string) {
	iconMap := make(map[string]string, len(icons)*4)
	if len(icons) == 0 {
		return nil, iconMap
	}
	sorted := make([]archiveEntry, len(icons))
	copy(sorted, icons)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].name < sorted[j].name
	})

	usedNames := make(map[string]bool, len(sorted))
	nextAttempt := make(map[string]int, len(sorted))
	plan := make([]plannedIcon, 0, len(sorted))

	for idx, item := range sorted {
		base := path.Base(item.name)
		cleanStem, ext := sanitizeIconParts(base, idx)
		baseKey := cleanStem + ext
		safeBase := sanitizeIconCandidate(cleanStem, ext, 0, idx)
		if usedNames[safeBase] {
			attempt := nextAttempt[baseKey]
			if attempt < 1 {
				attempt = 1
			}
			for usedNames[safeBase] {
				safeBase = sanitizeIconCandidate(cleanStem, ext, attempt, idx)
				attempt++
			}
			nextAttempt[baseKey] = attempt
		}
		usedNames[safeBase] = true

		plan = append(plan, plannedIcon{
			zipName:  item.name,
			fileName: safeBase,
			data:     item.data,
		})

		urlPath := "/api/v1/icons/" + packSlug + "/" + safeBase
		iconMap[item.name] = urlPath
		iconMap[strings.ToLower(item.name)] = urlPath
		if _, hasBase := iconMap[base]; !hasBase {
			iconMap[base] = urlPath
			iconMap[strings.ToLower(base)] = urlPath
		}
	}
	return plan, iconMap
}

func sanitizeIconFilename(base string, idx int) string {
	cleanStem, ext := sanitizeIconParts(base, idx)
	return sanitizeIconCandidate(cleanStem, ext, 0, idx)
}

func sanitizeIconParts(base string, idx int) (stem, ext string) {
	rawExt := path.Ext(base)
	ext = strings.ToLower(rawExt)
	rawStem := strings.TrimSuffix(base, rawExt)
	var b strings.Builder
	for _, r := range rawStem {
		var next string
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_' {
			next = string(r)
		} else {
			next = "-"
		}
		if b.Len()+len(next) > maxIconStemBytes {
			break
		}
		b.WriteString(next)
	}
	cleanStem := strings.Trim(b.String(), ".-_")
	if cleanStem == "" {
		cleanStem = fmt.Sprintf("icon-%d", idx+1)
	}
	return cleanStem, ext
}

func sanitizeIconCandidate(cleanStem, ext string, attempt, idx int) string {
	candidate := cleanStem + ext
	fallback := fmt.Sprintf("icon-%d%s", idx+1, ext)
	if attempt > 0 {
		candidate = fmt.Sprintf("%s-%d%s", cleanStem, attempt, ext)
		fallback = fmt.Sprintf("icon-%d-%d%s", idx+1, attempt, ext)
	}
	if safe, err := fsutil.SanitizeName(candidate, 120); err == nil {
		return safe
	}
	if safe, err := fsutil.SanitizeName(fallback, 120); err == nil {
		return safe
	}
	return fmt.Sprintf("icon-%d-%d.png", idx+1, attempt)
}

func clonePages(pages []domain.Page) []domain.Page {
	if pages == nil {
		return nil
	}
	out := make([]domain.Page, len(pages))
	for i, p := range pages {
		cp := p
		if p.Widgets != nil {
			cp.Widgets = make([]domain.MultiSpanWidget, len(p.Widgets))
			for j, w := range p.Widgets {
				cw := w
				if w.Config != nil {
					cfgCopy := make(map[string]any, len(w.Config))
					for k, v := range w.Config {
						cfgCopy[k] = v
					}
					cw.Config = cfgCopy
				}
				if w.LocalVars != nil {
					lvCopy := make(map[string]any, len(w.LocalVars))
					for k, v := range w.LocalVars {
						lvCopy[k] = v
					}
					cw.LocalVars = lvCopy
				}
				if w.Feedbacks != nil {
					cw.Feedbacks = append([]domain.Feedback(nil), w.Feedbacks...)
				}
				if w.ProfileOverrides != nil {
					poCopy := make(map[string]domain.GridPlacement, len(w.ProfileOverrides))
					for k, v := range w.ProfileOverrides {
						poCopy[k] = v
					}
					cw.ProfileOverrides = poCopy
				}
				if w.Action != nil {
					actCopy := *w.Action
					if w.Action.Params != nil {
						pCopy := make(map[string]any, len(w.Action.Params))
						for k, v := range w.Action.Params {
							pCopy[k] = v
						}
						actCopy.Params = pCopy
					}
					cw.Action = &actCopy
				}
				cp.Widgets[j] = cw
			}
		}
		out[i] = cp
	}
	return out
}

func detectPackType(entries map[string][]byte) (kind, name string, err error) {
	keys := sortedKeys(entries)

	for _, k := range keys {
		lower := strings.ToLower(k)
		if strings.HasSuffix(lower, ".sdprofile/manifest.json") || (lower == "manifest.json") {
			var pm profileRootManifest
			if jsonErr := json.Unmarshal(entries[k], &pm); jsonErr == nil && (pm.Pages != nil || pm.Device != nil || len(pm.Controllers) > 0 || len(pm.Actions) > 0) {
				n := strings.TrimSpace(pm.Name)
				if n == "" {
					n = strings.TrimSuffix(path.Base(path.Dir(k)), ".sdProfile")
					n = strings.TrimSuffix(n, ".sdprofile")
				}
				if n == "" || n == "." {
					n = "Stream Deck Profile"
				}
				return "profile", n, nil
			}
		}
	}

	for _, k := range keys {
		lower := strings.ToLower(k)
		if strings.Contains(lower, "/profiles/") && strings.HasSuffix(lower, "/manifest.json") {
			return "profile", "Stream Deck Profile", nil
		}
	}

	for _, k := range keys {
		lower := strings.ToLower(k)
		if strings.HasSuffix(lower, ".sdplugin/manifest.json") || lower == "manifest.json" {
			var pl pluginManifest
			if jsonErr := json.Unmarshal(entries[k], &pl); jsonErr == nil && (len(pl.Actions) > 0 || pl.UUID != "" || pl.CodePath != "") {
				n := strings.TrimSpace(pl.Name)
				if n == "" {
					n = strings.TrimSuffix(path.Base(path.Dir(k)), ".sdPlugin")
					n = strings.TrimSuffix(n, ".sdplugin")
				}
				if n == "" || n == "." {
					n = "Stream Deck Plugin"
				}
				return "plugin", n, nil
			}
		}
	}

	return "", "", errors.New("no valid .streamDeckProfile or .streamDeckPlugin manifest found in archive")
}

// --- .streamDeckProfile structures ---

type profileRootManifest struct {
	Name        string                   `json:"Name"`
	Device      map[string]any           `json:"Device,omitempty"`
	Pages       *profilePagesRef         `json:"Pages,omitempty"`
	Controllers []profileController      `json:"Controllers,omitempty"`
	Actions     map[string]profileAction `json:"Actions,omitempty"`
}

type profilePagesRef struct {
	Current string   `json:"Current"`
	Pages   []string `json:"Pages"`
}

type profilePageManifest struct {
	Name        string                   `json:"Name"`
	Controllers []profileController      `json:"Controllers,omitempty"`
	Actions     map[string]profileAction `json:"Actions,omitempty"`
}

type profileController struct {
	Type    string                   `json:"Type"`
	Actions map[string]profileAction `json:"Actions"`
}

type profileAction struct {
	Name     string               `json:"Name"`
	UUID     string               `json:"UUID"`
	Settings map[string]any       `json:"Settings,omitempty"`
	States   []profileActionState `json:"States,omitempty"`
}

type profileActionState struct {
	Title string `json:"Title"`
	Image string `json:"Image"`
}

func parseProfilePages(entries map[string][]byte, iconMap map[string]string, packSlug string) ([]domain.Page, error) {
	keys := sortedKeys(entries)

	var rootPath string
	var rootManifest profileRootManifest
	for _, k := range keys {
		lower := strings.ToLower(k)
		if strings.HasSuffix(lower, ".sdprofile/manifest.json") || lower == "manifest.json" {
			if err := json.Unmarshal(entries[k], &rootManifest); err == nil {
				rootPath = k
				break
			}
		}
	}

	// Collect page manifest paths in declared order when available.
	pageManifestPaths := make([]string, 0)
	seenPaths := make(map[string]bool)
	if rootManifest.Pages != nil && len(rootManifest.Pages.Pages) > 0 {
		rootDir := path.Dir(rootPath)
		for _, pid := range rootManifest.Pages.Pages {
			for _, k := range keys {
				lower := strings.ToLower(k)
				targetSuffix := strings.ToLower("/profiles/" + pid + "/manifest.json")
				relTarget := strings.ToLower("profiles/" + pid + "/manifest.json")
				if strings.HasSuffix(lower, targetSuffix) || lower == relTarget || (rootDir != "." && strings.EqualFold(k, path.Join(rootDir, "Profiles", pid, "manifest.json"))) {
					if !seenPaths[k] {
						seenPaths[k] = true
						pageManifestPaths = append(pageManifestPaths, k)
					}
				}
			}
		}
	}

	for _, k := range keys {
		lower := strings.ToLower(k)
		if (strings.Contains(lower, "/profiles/") || strings.HasPrefix(lower, "profiles/")) && strings.HasSuffix(lower, "/manifest.json") {
			if !seenPaths[k] {
				seenPaths[k] = true
				pageManifestPaths = append(pageManifestPaths, k)
			}
		}
	}

	// First pass: assign deterministic page IDs so page-switch actions can target sibling pages.
	pageIDs := make([]string, len(pageManifestPaths))
	for i, mp := range pageManifestPaths {
		dirName := path.Base(path.Dir(mp))
		pageIDs[i] = fmt.Sprintf("sd-%s-p%d-%s", packSlug, i+1, sanitizePackSlug(dirName))
	}

	var pages []domain.Page
	packRoot := ""
	if rootPath != "" {
		packRoot = path.Dir(rootPath)
	}

	for i, mp := range pageManifestPaths {
		var pm profilePageManifest
		if err := json.Unmarshal(entries[mp], &pm); err != nil {
			continue
		}
		actions := collectKeypadActions(pm.Controllers, pm.Actions)
		title := strings.TrimSpace(pm.Name)
		if title == "" {
			title = fmt.Sprintf("PAGE %d", i+1)
		}
		nextPageID := pageIDs[i]
		if len(pageIDs) > 1 {
			nextPageID = pageIDs[(i+1)%len(pageIDs)]
		}
		page := buildProfilePage(pageIDs[i], title, path.Dir(mp), packRoot, actions, iconMap, nextPageID)
		pages = append(pages, page)
	}

	// Fallback: actions directly inside root manifest if no Profiles/<id>/manifest.json files exist.
	if len(pages) == 0 && (len(rootManifest.Controllers) > 0 || len(rootManifest.Actions) > 0) {
		actions := collectKeypadActions(rootManifest.Controllers, rootManifest.Actions)
		title := strings.TrimSpace(rootManifest.Name)
		if title == "" {
			title = "STREAM DECK"
		}
		pid := fmt.Sprintf("sd-%s-p1", packSlug)
		pages = append(pages, buildProfilePage(pid, title, packRoot, packRoot, actions, iconMap, pid))
	}

	if len(pages) == 0 {
		return nil, errors.New("profile contains no pages or actions")
	}
	return pages, nil
}

func collectKeypadActions(controllers []profileController, fallback map[string]profileAction) map[string]profileAction {
	out := make(map[string]profileAction)
	for _, c := range controllers {
		if c.Type != "" && !strings.EqualFold(c.Type, "Keypad") {
			continue
		}
		for coord, act := range c.Actions {
			out[coord] = act
		}
	}
	if len(out) == 0 && len(fallback) > 0 {
		for coord, act := range fallback {
			out[coord] = act
		}
	}
	return out
}

func buildProfilePage(pageID, title, pageDir, packRoot string, actions map[string]profileAction, iconMap map[string]string, nextPageID string) domain.Page {
	coords := sortedKeys(actions)
	maxCol, maxRow := 5, 3
	type placedAction struct {
		col int
		row int
		act profileAction
	}
	placed := make([]placedAction, 0, len(coords))

	for _, coord := range coords {
		parts := strings.Split(coord, ",")
		if len(parts) != 2 {
			continue
		}
		col, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
		row, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err1 != nil || err2 != nil || col < 0 || row < 0 || col >= 24 || row >= 24 {
			continue
		}
		if col > maxCol {
			maxCol = col
		}
		if row > maxRow {
			maxRow = row
		}
		placed = append(placed, placedAction{col: col, row: row, act: actions[coord]})
	}

	cols := maxCol + 1
	if cols < 6 {
		cols = 6
	}
	if cols > 24 {
		cols = 24
	}
	rows := maxRow + 1
	if rows < 4 {
		rows = 4
	}
	if rows > 24 {
		rows = 24
	}

	widgets := make([]domain.MultiSpanWidget, 0, len(placed))
	for i, item := range placed {
		act := item.act
		wTitle := ""
		var imgRef string
		if len(act.States) > 0 {
			wTitle = strings.TrimSpace(act.States[0].Title)
			imgRef = strings.TrimSpace(act.States[0].Image)
		}
		if wTitle == "" {
			wTitle = strings.TrimSpace(act.Name)
		}
		if wTitle == "" {
			wTitle = fmt.Sprintf("KEY %d,%d", item.col, item.row)
		}

		cfg := map[string]any{
			"importedUuid": act.UUID,
		}
		if iconURL := resolveIconURL(pageDir, packRoot, imgRef, iconMap); iconURL != "" {
			cfg["iconUrl"] = iconURL
		}

		wType, wAction := mapStreamDeckAction(act, nextPageID)
		widgets = append(widgets, domain.MultiSpanWidget{
			ID:      fmt.Sprintf("%s-w%d-%d-%d", pageID, i+1, item.col, item.row),
			Type:    wType,
			Title:   wTitle,
			Col:     item.col,
			Row:     item.row,
			ColSpan: 1,
			RowSpan: 1,
			Scope:   domain.ScopeHUDView,
			Config:  cfg,
			Action:  wAction,
		})
	}

	return domain.Page{
		ID:      pageID,
		Title:   title,
		Columns: cols,
		Rows:    rows,
		Widgets: widgets,
	}
}

func mapStreamDeckAction(act profileAction, nextPageID string) (string, *domain.WidgetAction) {
	lower := strings.ToLower(act.UUID)
	switch {
	case strings.Contains(lower, "multimedia") || strings.Contains(lower, ".media"):
		target := "play_pause"
		if act.Settings != nil {
			if raw, ok := act.Settings["action"].(string); ok && strings.TrimSpace(raw) != "" {
				target = strings.ToLower(strings.TrimSpace(raw))
			}
		}
		return "media", &domain.WidgetAction{
			Kind:   "media",
			Target: target,
		}
	case strings.Contains(lower, "switchprofile") || strings.Contains(lower, ".profile") || strings.Contains(lower, "page"):
		target := nextPageID
		if target == "" {
			target = "overview"
		}
		return "button", &domain.WidgetAction{
			Kind:   "page",
			Target: target,
		}
	default:
		return "button", &domain.WidgetAction{
			Kind:   "none",
			Target: act.UUID,
		}
	}
}

// --- .streamDeckPlugin structures ---

type pluginManifest struct {
	Name        string             `json:"Name"`
	Author      string             `json:"Author"`
	Version     string             `json:"Version"`
	UUID        string             `json:"UUID"`
	Icon        string             `json:"Icon"`
	CodePath    string             `json:"CodePath"`
	Description string             `json:"Description"`
	Actions     []pluginActionSpec `json:"Actions"`
}

type pluginActionSpec struct {
	Name    string               `json:"Name"`
	UUID    string               `json:"UUID"`
	Icon    string               `json:"Icon"`
	Tooltip string               `json:"Tooltip"`
	States  []profileActionState `json:"States,omitempty"`
}

func parsePluginPages(entries map[string][]byte, iconMap map[string]string, packSlug string) ([]domain.Page, error) {
	keys := sortedKeys(entries)

	var manifestPath string
	var pm pluginManifest
	found := false
	for _, k := range keys {
		lower := strings.ToLower(k)
		if strings.HasSuffix(lower, ".sdplugin/manifest.json") || lower == "manifest.json" {
			if err := json.Unmarshal(entries[k], &pm); err == nil {
				manifestPath = k
				found = true
				break
			}
		}
	}
	if !found {
		return nil, errors.New("plugin manifest.json not found")
	}

	packRoot := path.Dir(manifestPath)
	pluginTitle := strings.TrimSpace(pm.Name)
	if pluginTitle == "" {
		pluginTitle = packSlug
	}

	const cols = 6
	const rows = 4
	const perPage = cols * rows

	if len(pm.Actions) == 0 {
		cfg := map[string]any{
			"importedUuid": pm.UUID,
		}
		if iconURL := resolveIconURL(packRoot, packRoot, pm.Icon, iconMap); iconURL != "" {
			cfg["iconUrl"] = iconURL
		}
		return []domain.Page{
			{
				ID:      fmt.Sprintf("sd-%s-p1", packSlug),
				Title:   pluginTitle,
				Columns: cols,
				Rows:    rows,
				Widgets: []domain.MultiSpanWidget{
					{
						ID:      fmt.Sprintf("sd-%s-info", packSlug),
						Type:    "button",
						Title:   pluginTitle,
						Col:     0,
						Row:     0,
						ColSpan: 1,
						RowSpan: 1,
						Scope:   domain.ScopeHUDView,
						Config:  cfg,
						Action:  &domain.WidgetAction{Kind: "none", Target: pm.UUID},
					},
				},
			},
		}, nil
	}

	var pages []domain.Page
	for start := 0; start < len(pm.Actions); start += perPage {
		end := start + perPage
		if end > len(pm.Actions) {
			end = len(pm.Actions)
		}
		pageIdx := len(pages) + 1
		pageID := fmt.Sprintf("sd-%s-p%d", packSlug, pageIdx)
		pageTitle := pluginTitle
		if len(pm.Actions) > perPage {
			pageTitle = fmt.Sprintf("%s (%d)", pluginTitle, pageIdx)
		}

		widgets := make([]domain.MultiSpanWidget, 0, end-start)
		for i, act := range pm.Actions[start:end] {
			wTitle := strings.TrimSpace(act.Name)
			if wTitle == "" && len(act.States) > 0 {
				wTitle = strings.TrimSpace(act.States[0].Title)
			}
			if wTitle == "" {
				wTitle = fmt.Sprintf("ACTION %d", start+i+1)
			}
			uuid := act.UUID
			if uuid == "" {
				uuid = fmt.Sprintf("%s.action-%d", pm.UUID, start+i+1)
			}
			cfg := map[string]any{
				"importedUuid": uuid,
			}
			iconRef := strings.TrimSpace(act.Icon)
			if iconRef == "" && len(act.States) > 0 {
				iconRef = strings.TrimSpace(act.States[0].Image)
			}
			if iconRef == "" {
				iconRef = strings.TrimSpace(pm.Icon)
			}
			if iconURL := resolveIconURL(packRoot, packRoot, iconRef, iconMap); iconURL != "" {
				cfg["iconUrl"] = iconURL
			}

			widgets = append(widgets, domain.MultiSpanWidget{
				ID:      fmt.Sprintf("%s-a%d", pageID, start+i+1),
				Type:    "button",
				Title:   wTitle,
				Col:     i % cols,
				Row:     i / cols,
				ColSpan: 1,
				RowSpan: 1,
				Scope:   domain.ScopeHUDView,
				Config:  cfg,
				Action:  &domain.WidgetAction{Kind: "none", Target: uuid},
			})
		}

		pages = append(pages, domain.Page{
			ID:      pageID,
			Title:   pageTitle,
			Columns: cols,
			Rows:    rows,
			Widgets: widgets,
		})
	}
	return pages, nil
}

func resolveIconURL(baseDir, packRoot, ref string, iconMap map[string]string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	ref = strings.ReplaceAll(ref, "\\", "/")
	ref = strings.TrimPrefix(ref, "./")

	candidates := make([]string, 0, 12)
	addCandidate := func(p string) {
		p = strings.TrimPrefix(path.Clean(p), "./")
		if p == "" || p == "." {
			return
		}
		candidates = append(candidates, p)
		if path.Ext(p) == "" {
			for _, ext := range []string{".png", ".svg", ".jpg", ".jpeg"} {
				candidates = append(candidates, p+ext)
			}
		}
	}

	if baseDir != "" && baseDir != "." {
		addCandidate(path.Join(baseDir, ref))
	}
	if packRoot != "" && packRoot != "." {
		addCandidate(path.Join(packRoot, ref))
	}
	addCandidate(ref)
	addCandidate(path.Base(ref))

	for _, c := range candidates {
		if urlPath, ok := iconMap[c]; ok {
			return urlPath
		}
		if urlPath, ok := iconMap[strings.ToLower(c)]; ok {
			return urlPath
		}
	}
	return ""
}

func ensureValidBaseDeck(base domain.Deck, fallbackName string) domain.Deck {
	if base.Version <= 0 {
		base.Version = 1
	}
	if strings.TrimSpace(base.Name) == "" {
		base.Name = fallbackName
		if strings.TrimSpace(base.Name) == "" {
			base.Name = "Cyberdeck"
		}
	}
	if base.Theme == "" {
		base.Theme = "dark"
	}
	if base.ClockMode == "" {
		base.ClockMode = "dotmatrix"
	}
	if base.Columns < 1 || base.Columns > 24 {
		base.Columns = 6
	}
	if base.Rows < 1 || base.Rows > 24 {
		base.Rows = 4
	}
	if base.AudioProfiles == nil {
		base.AudioProfiles = domain.DefaultAudioProfiles()
	}
	return base
}

func buildReplacedDeck(base domain.Deck, packName string, pages []domain.Page) domain.Deck {
	theme := base.Theme
	if theme == "" {
		theme = "dark"
	}
	clockMode := base.ClockMode
	if clockMode == "" {
		clockMode = "dotmatrix"
	}
	profiles := base.AudioProfiles
	if profiles == nil {
		profiles = domain.DefaultAudioProfiles()
	}
	name := strings.TrimSpace(packName)
	if name == "" {
		name = "Imported Stream Deck"
	}
	return domain.Deck{
		Version:       1,
		Name:          name,
		Theme:         theme,
		ClockMode:     clockMode,
		Columns:       6,
		Rows:          4,
		ActivePageID:  pages[0].ID,
		StickyWidgets: []domain.MultiSpanWidget{},
		Pages:         pages,
		AudioProfiles: profiles,
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
