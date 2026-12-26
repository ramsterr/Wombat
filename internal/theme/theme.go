// Package theme carries the palette catalog the opentui frontend reads from
// the Go bridge. It is plain data: no terminal rendering lives here.
package theme

import (
	_ "embed"
	"encoding/json"
)

// ThemeInfo is the frontend-facing view of a theme.
type ThemeInfo struct {
	Name   string            `json:"name"`
	Label  string            `json:"label"`
	Blurb  string            `json:"blurb"`
	Colors map[string]string `json:"colors"`
}

//go:embed catalog.json
var catalogJSON []byte

var catalog = mustParse(catalogJSON)

// Catalog returns every palette in display order.
func Catalog() []ThemeInfo {
	out := make([]ThemeInfo, len(catalog))
	for i, t := range catalog {
		colors := make(map[string]string, len(t.Colors))
		for k, v := range t.Colors {
			colors[k] = v
		}
		out[i] = ThemeInfo{Name: t.Name, Label: t.Label, Blurb: t.Blurb, Colors: colors}
	}
	return out
}

func mustParse(data []byte) []ThemeInfo {
	var out []ThemeInfo
	if err := json.Unmarshal(data, &out); err != nil {
		panic("theme: invalid catalog.json: " + err.Error())
	}
	return out
}
