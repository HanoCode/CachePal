// Package extras implements the three optional "review" sidecars that sit
// beside cache cleaning: large files, similar photos, and app residues.
//
// All three are OFF by default, produce data only, and reuse the same
// policy → clean → trash → undo pipeline when the user selects something.
// Nothing here deletes on its own.
package extras

import (
	"context"
	"crypto/sha256"
	"hash/fnv"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// LargeFile is one oversized file surfaced for review.
type LargeFile struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Modified string `json:"modified,omitempty"`
}

// LargeFiles walks roots up to depth and returns files at least minMB,
// largest first. Unreadable paths are skipped, never fatal.
func LargeFiles(ctx context.Context, roots []string, minMB, depth, limit int) []LargeFile {
	if minMB <= 0 {
		minMB = 100
	}
	if depth <= 0 {
		depth = 2
	}
	threshold := int64(minMB) << 20
	var out []LargeFile
	for _, root := range roots {
		if ctx.Err() != nil {
			break
		}
		base := 0
		if strings.HasPrefix(root, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				root = filepath.Join(home, root[2:])
			}
		}
		if info, err := os.Stat(root); err == nil && !info.IsDir() {
			base = strings.Count(root, string(filepath.Separator))
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil || limit > 0 && len(out) >= limit {
				return filepath.SkipAll
			}
			if err != nil || d.IsDir() {
				return nil
			}
			if base > 0 && strings.Count(p, string(filepath.Separator))-base > depth {
				return filepath.SkipDir
			}
			info, e := d.Info()
			if e != nil || info.Size() < threshold {
				return nil
			}
			out = append(out, LargeFile{
				Path: p, Size: info.Size(),
				Modified: info.ModTime().UTC().Format(time.RFC3339),
			})
			return nil
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Size > out[j].Size })
	return out
}

// PhotoGroup is a set of perceptually similar images.
type PhotoGroup struct {
	Hash  string   `json:"hash"`
	Files []string `json:"files"`
}

// dHash returns a 64-bit difference hash; unsupported formats (e.g. HEIC)
// return ok=false so callers can fall back to strict file hashing.
func dHash(path string) (uint64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return 0, false
	}
	gray := image.NewGray(image.Rect(0, 0, 9, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 9; x++ {
			gray.SetGray(x, y, color.Gray{Y: uint8(pixel(img, x, y))})
		}
	}
	var h uint64
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			h <<= 1
			if gray.GrayAt(x, y).Y > gray.GrayAt(x+1, y).Y {
				h |= 1
			}
		}
	}
	return h, true
}

func pixel(img image.Image, x, y int) uint32 {
	b := img.Bounds()
	sx := b.Min.X + x*b.Dx()/9
	sy := b.Min.Y + y*b.Dy()/8
	r, g, bl, _ := img.At(sx, sy).RGBA()
	return (r>>8 + g>>8 + bl>>8) / 3
}

func bitsOn(v uint64) int {
	n := 0
	for v != 0 {
		v &= v - 1
		n++
	}
	return n
}

// SimilarPhotos groups images by dHash with Hamming distance <= maxDist.
// Only groups with 2+ members are returned; scanning is capped by limit.
// Unsupported formats fall back to SHA-256 of file bytes (exact duplicates).
func SimilarPhotos(ctx context.Context, roots []string, maxDist, limit int) []PhotoGroup {
	if maxDist < 0 || maxDist > 8 {
		maxDist = 4
	}
	if limit <= 0 {
		limit = 5000
	}
	type entry struct {
		path string
		hash uint64
		ok   bool
		raw  string
	}
	var entries []entry
	seen := 0
	for _, root := range roots {
		if ctx.Err() != nil || seen >= limit {
			break
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil || seen >= limit {
				return filepath.SkipAll
			}
			if err != nil || d.IsDir() {
				return nil
			}
			switch strings.ToLower(filepath.Ext(p)) {
			case ".jpg", ".jpeg", ".png", ".gif":
			default:
				return nil
			}
			seen++
			e := entry{path: p}
			e.hash, e.ok = dHash(p)
			if !e.ok {
				if f, err := os.Open(p); err == nil {
					h := sha256.New()
					_, _ = io.Copy(h, f)
					f.Close()
					e.raw = fmtHash(h.Sum(nil))
				}
			}
			entries = append(entries, e)
			return nil
		})
	}
	var groups []PhotoGroup
	used := make([]bool, len(entries))
	for i := range entries {
		if used[i] {
			continue
		}
		g := PhotoGroup{Files: []string{entries[i].path}}
		used[i] = true
		for j := i + 1; j < len(entries); j++ {
			if used[j] {
				continue
			}
			same := false
			if entries[i].ok && entries[j].ok {
				same = bitsOn(entries[i].hash^entries[j].hash) <= maxDist
			} else if entries[i].raw != "" && entries[i].raw == entries[j].raw {
				same = true
			}
			if same {
				g.Files = append(g.Files, entries[j].path)
				used[j] = true
			}
		}
		if len(g.Files) > 1 {
			h := fnv.New64a()
			_, _ = h.Write([]byte(g.Files[0]))
			g.Hash = fmtHash(h.Sum(nil))
			groups = append(groups, g)
		}
	}
	return groups
}

func fmtHash(b []byte) string {
	const hex = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, v := range b {
		out[i*2] = hex[v>>4]
		out[i*2+1] = hex[v&15]
	}
	return string(out)
}
