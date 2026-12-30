package deezer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (o DownloadOptions) validate() error {
	if o.Quality != nil && (*o.Quality < QualityNormal || *o.Quality > QualityLossless) {
		return fmt.Errorf("invalid download quality")
	}
	if o.Pattern == "" {
		return nil
	}
	parts := strings.Split(o.Pattern, "/")
	if len(parts) > 8 || strings.ContainsAny(o.Pattern, "\\:") {
		return fmt.Errorf("invalid download pattern")
	}
	for _, part := range parts {
		rest := strings.NewReplacer("{artist}", "", "{album}", "", "{number}", "", "{title}", "").Replace(part)
		if strings.Trim(part, " .") == "" || strings.ContainsAny(rest, "{}") {
			return fmt.Errorf("invalid download pattern component %q", part)
		}
	}
	return nil
}

// Capture the preference once, including for token refresh and fallback tracks.
func (c *Client) exportResolver(o DownloadOptions) planResolverFunc {
	if o.planResolver != nil {
		return o.planResolver
	}
	q := c.Quality()
	if o.Quality != nil {
		q = *o.Quality
	}
	return func(id string) (*StreamPlan, error) { return c.prepareStream(id, q) }
}

// Split the template before expanding metadata. A title can never add a
// directory. Keep the ID suffix even when two titles truncate to the same name.
func exportPath(dir string, pattern string, t Track, plan *StreamPlan) (string, error) {
	ext := "mp3"
	if strings.Contains(strings.ToUpper(plan.Format), "FLAC") {
		ext = "flac"
	}
	if pattern == "" {
		return filepath.Join(dir, trackFileName(t, ext)), nil
	}
	number := ""
	if t.TrackNumber > 0 {
		number = fmt.Sprintf("%02d", t.TrackNumber)
	}
	expand := strings.NewReplacer("{artist}", t.ArtistLine(), "{album}", t.AlbumName, "{number}", number, "{title}", t.Name)
	parts := strings.Split(pattern, "/")
	for i, part := range parts {
		name := strings.TrimRight(sanitizeFilename(expand.Replace(part)), " .")
		if i < len(parts)-1 && !filepath.IsLocal(name) {
			name = "_" + name
		}
		if name == "" {
			name = "track"
		}
		parts[i] = name
	}
	leaf := parts[len(parts)-1]
	if len(parts) > 1 {
		base := dir
		if base == "" {
			base = "."
		}
		root, err := os.OpenRoot(base)
		if err != nil {
			return "", err
		}
		defer func() { _ = root.Close() }()
		rel := filepath.Join(parts[:len(parts)-1]...)
		if err := root.MkdirAll(rel, 0755); err != nil {
			return "", folderErr(base, err)
		}
		dir = filepath.Join(dir, rel)
	}
	filename := exportFilename(leaf, t.ID, ext)
	if !filepath.IsLocal(filename) {
		filename = "_" + filename
	}
	return filepath.Join(dir, filename), nil
}
