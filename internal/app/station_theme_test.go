package app

import (
	"github.com/egoist/mygo/ui"
	"os"
	"testing"
)

// A light application theme must not leave a dark rectangle behind the short-drama catalog.
func TestStationCatalogUsesApplicationBackground(t *testing.T) {
	for _, dark := range []bool{false, true} {
		a, _, _ := stationCatalogFixture(t)
		tt := ui.NewTester(func(c *ui.Context) {
			theme := *c.Theme()
			a.pal = paletteFor(&theme)
			a.dramasPage(c)
		}, 1200, 900)
		tt.SetDark(dark)
		tt.Frame()
		image := tt.Image()
		x := image.Bounds().Dx() / 2
		y := image.Bounds().Dy() - 120
		r, g, b, _ := image.At(x, y).RGBA()
		if !dark && (r < 60000 || g < 60000 || b < 60000) {
			t.Fatalf("light catalog retained fixed dark background: %d,%d,%d", r, g, b)
		}
		if dark && (r > 10000 || g > 10000 || b > 10000) {
			t.Fatalf("dark catalog ignored application theme: %d,%d,%d", r, g, b)
		}
		if directory := os.Getenv("NM_FRAMES"); directory != "" {
			name := "station-original-light.png"
			if dark {
				name = "station-original-dark.png"
			}
			stationDiscoveryFrame(t, tt, directory, name)
		}
	}
}
