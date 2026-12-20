package feeds

import (
	"fmt"
	"os"
	"sort"

	"github.com/nawaznotnatty/cyberdeck/internal/infra/fsutil"
	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

func (p *Provider) ListFiles() ([]providers.FileEntry, error) {
	entries, err := os.ReadDir(p.cfg.DropDir)
	if err != nil {
		return nil, err
	}
	out := make([]providers.FileEntry, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, providers.FileEntry{Name: e.Name(), Size: info.Size(), ModTime: info.ModTime().UTC()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModTime.After(out[j].ModTime) })
	return out, nil
}

// SanitizeDropName rejects traversal (..), absolute paths, separators, and control characters.
func SanitizeDropName(name string) (string, error) {
	return fsutil.SanitizeName(name, 180)
}

func (p *Provider) SaveFile(name string, data []byte) (providers.FileEntry, error) {
	if len(data) > MaxDropFileBytes {
		return providers.FileEntry{}, fmt.Errorf("file exceeds %d byte cap", MaxDropFileBytes)
	}
	clean, info, err := fsutil.NewSandboxDir(p.cfg.DropDir).WriteAtomic(name, data, 0o600)
	if err != nil {
		return providers.FileEntry{}, err
	}
	return providers.FileEntry{Name: clean, Size: info.Size(), ModTime: info.ModTime().UTC()}, nil
}

func (p *Provider) OpenFilePath(name string) (string, error) {
	return fsutil.NewSandboxDir(p.cfg.DropDir).ResolveRead(name)
}
