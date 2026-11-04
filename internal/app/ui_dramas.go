package app

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

// Short dramas use only the Station catalog; numeric-ID theater playback is retired.
func (a *app) dramasPage(c *ui.Context) {
	a.ensureStationCatalog()
	if a.stationCatalog.selectedID != "" {
		a.stationTheater(c)
		return
	}
	a.stationCatalogPage(c)
}

func formatViews(count int64) string {
	if count >= 10000 {
		return fmt.Sprintf("%.1f万", float64(count)/10000.0)
	}
	return fmt.Sprintf("%d", count)
}
