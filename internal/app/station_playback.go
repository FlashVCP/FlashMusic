package app

import (
	"context"
	"fmt"
	"time"
)



// The UI owns the request generation. Cancellation is not a server detach receipt.

func (a *app) cancelStationPlayback() {

	vm := a.stationCatalog

	if vm == nil {

		return

	}

	vm.playbackGeneration++

	if vm.playbackCancel != nil {

		vm.playbackCancel()

		vm.playbackCancel = nil

	}

	vm.playbackLoading = false

	vm.playbackAction = ""

	vm.preparation = nil

	vm.playbackReady = false

	vm.playbackMetrics = stationOriginMetrics{}

	a.dramaPlaying = false

	if a.stationBridge != nil {

		a.stationBridge.retire()

	}

	if a.stationWeb != nil {

		web := a.stationWeb

		a.stationWeb = nil

		web.Destroy()

	}

	if p := vm.originPlayback; p != nil {

		vm.originPlayback = nil

		p.Invalidate()

		go func() {

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)

			defer cancel()

			_ = p.Release(ctx)

		}()

	}

}



func (a *app) selectStationEpisode(id string) {

	vm := a.stationCatalog

	if vm == nil || id == vm.selectedEpisodeID {

		return

	}

	for _, episode := range vm.episodes {

		if episode.EpisodeID == id {

			a.cancelStationPlayback()

			vm.selectedEpisodeID = id

			a.setStationCurrentEpisodeNumber(episode.EpisodeNumber)

			vm.notice = fmt.Sprintf("已选第 %d 集，正在起播...", episode.EpisodeNumber)

			a.startStationPlayback()

			return

		}

	}

}



// Only an explicit play gesture prepares media. A preparing response cannot open

// the WebView or become a session, key, gateway, or playback authorization.

func (a *app) startStationPlayback() {
	vm := a.stationCatalog
	if vm == nil || vm.playbackLoading {
		return
	}
	if vm.playbackReady {
		if a.stationWeb != nil {
			a.stationWeb.Page().Eval("togglePlay()")
		}
		return
	}
	if a.route.page != pageDramas || vm.selectedID == "" {
		return
	}
	episodeNumber := a.getStationCurrentEpisodeNumber()
	if episodeNumber < 1 {
		episodeNumber = 1
	}
	a.setStationCurrentEpisodeNumber(episodeNumber)
	for _, ep := range vm.episodes {
		if ep.EpisodeNumber == episodeNumber {
			vm.selectedEpisodeID = ep.EpisodeID
			break
		}
	}

	vm.playbackGeneration++
	generation := vm.playbackGeneration
	vm.playbackLoading = true
	vm.notice = "正在加载母带高清播放流..."
	a.redraw()

	// 方案 A：直接挂载基于本地 Cloudflare 隧道的至臻嵌入播放器
	if err := a.mountStationDirectEmbed(vm.selected.Title, episodeNumber, generation); err != nil {
		vm.playbackLoading = false
		vm.notice = "播放器加载失败，请重试。"
		a.redraw()
		return
	}
}


