package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

var rtcTrialID = regexp.MustCompile(`^flashrtc-task1-[a-zA-Z0-9-]{1,80}$`)

type rtcTrialResult struct {
	Passed           bool     `json:"passed"`
	FirstAudioMs     *float64 `json:"firstAudioMs"`
	FirstVideoMs     *float64 `json:"firstVideoMs"`
	ContinuousMs     *float64 `json:"continuousMs"`
	AudioLossPercent *float64 `json:"audioLossPercent"`
	VideoLossPercent *float64 `json:"videoLossPercent"`
	Paths            []string `json:"paths"`
}

type rtcTrialState struct {
	Version int             `json:"version"`
	RunID   string          `json:"runId"`
	Phase   string          `json:"phase"`
	Code    string          `json:"code"`
	Receipt string          `json:"receipt"`
	Result  *rtcTrialResult `json:"result"`
}

func readRTCTrialState(dir string) (rtcTrialState, error) {
	if !filepath.IsAbs(dir) {
		return rtcTrialState{}, errors.New("trial directory must be absolute")
	}
	f, err := os.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		return rtcTrialState{}, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 32769))
	var s rtcTrialState
	if err != nil || len(raw) > 32768 || json.Unmarshal(raw, &s) != nil || s.Version != 1 || !rtcTrialID.MatchString(s.RunID) {
		return rtcTrialState{}, errors.New("invalid probe state")
	}
	return s, nil
}

func writeRTCTrialCommand(dir, runID, command string) error {
	if !filepath.IsAbs(dir) || !rtcTrialID.MatchString(runID) || (command != "network-confirmed" && command != "cancel") {
		return errors.New("invalid probe command")
	}
	file, err := os.OpenFile(filepath.Join(dir, command+"."+runID), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return file.Close()
}

func rtcTrialPhase(phase string) (string, bool) {
	switch phase {
	case "preparing":
		return "正在准备探针", true
	case "standby":
		return "已待命，可以切到 iPhone 热点", true
	case "waiting_network":
		return "正在核验热点出口和 Tigerwise 连通性", true
	case "waiting_mac":
		return "等待 Mac 加入测试房间", true
	case "running":
		return "正在采集 60 秒双向音视频", true
	case "completed":
		return "本端测试完成", false
	case "failed":
		return "测试未通过", false
	case "cancelled":
		return "测试已取消", false
	default:
		return "等待探针状态", false
	}
}

func (a *app) drawNodeRTCTrial(c *ui.Context, dir string) {
	s, err := readRTCTrialState(dir)
	p := a.getNodeService()
	pal := a.pal
	title, active := rtcTrialPhase(s.Phase)
	if err != nil {
		title = "等待探针准备"
	}
	if err != nil || active {
		c.After(350 * time.Millisecond)
	}
	sent := func(action string) bool {
		_, err := os.Stat(filepath.Join(dir, action+"."+s.RunID))
		return err == nil
	}
	command := func(action string) {
		current, err := readRTCTrialState(dir)
		_, running := rtcTrialPhase(current.Phase)
		if err != nil || current.RunID != s.RunID || !running ||
			(action == "network-confirmed" && current.Phase != "standby") {
			p.trialMessage = "探针状态已变化，请重新查看。"
			return
		}
		if writeRTCTrialCommand(dir, s.RunID, action) != nil {
			p.trialMessage = "未能写入测试操作。"
			return
		}
		p.trialMessage = ""
	}
	ui.Column(c.Key("rtc-task1")).Padding(16).Gap(8).Radius(12).Border(1, pal.hairline).Children(func() {
		ui.Text(c, "Mac / Dell 异网测试").FontSize(15).FontWeight(700).TextColor(pal.text)
		ui.Text(c, title).FontSize(14).TextColor(pal.text)
		if s.Phase == "standby" {
			ui.Text(c, "Dell 连上 iPhone 热点并确认网页能打开后，点击确认。").FontSize(12).TextColor(pal.muted)
		}
		if active {
			ui.Row(c.Key("rtc-actions")).Wrap().Gap(8).Children(func() {
				ui.PrimaryButton(c.Key("rtc-confirm"), "确认热点能上网").
					Disabled(s.Phase != "standby" || sent("network-confirmed") || sent("cancel")).
					OnClick(func() { command("network-confirmed") })
				ui.Button(c.Key("rtc-cancel"), "取消测试").Disabled(sent("cancel")).
					OnClick(func() { command("cancel") })
			})
		}
		if s.Code != "" {
			ui.Text(c, s.Code).FontSize(12).TextColor(pal.muted).Selectable()
		}
		if p.trialMessage != "" {
			ui.Text(c, p.trialMessage).FontSize(12).TextColor(pal.muted)
		}
		if s.Result != nil {
			a.drawNodeRTCResult(c, s.Result)
		}
		if s.Receipt == "receipt.json" {
			path := filepath.Join(dir, s.Receipt)
			ui.Button(c.Key("rtc-receipt"), "复制本端回执路径").OnClick(func() {
				if copyText(path) != nil {
					p.trialMessage = "未能复制回执路径。"
				}
			})
		}
	})
}

func (a *app) drawNodeRTCResult(c *ui.Context, r *rtcTrialResult) {
	status := "本端未达到 60 秒"
	if r.Passed && r.ContinuousMs != nil && *r.ContinuousMs >= 60000 {
		status = "本端通过 60 秒"
	}
	ui.Text(c, status).FontSize(14).FontWeight(600).TextColor(a.pal.text)
	for _, field := range []struct {
		name, unit string
		value      *float64
	}{
		{"首音", "ms", r.FirstAudioMs}, {"首帧", "ms", r.FirstVideoMs},
		{"连续收发", "ms", r.ContinuousMs}, {"音频丢包", "%", r.AudioLossPercent},
		{"视频丢包", "%", r.VideoLossPercent},
	} {
		if field.value != nil {
			ui.Text(c, fmt.Sprintf("%s  %.2f %s", field.name, *field.value, field.unit)).FontSize(12).TextColor(a.pal.muted)
		}
	}
	if len(r.Paths) > 0 {
		ui.Text(c, "媒体路径  "+strings.Join(r.Paths, " · ")).FontSize(12).TextColor(a.pal.muted).Selectable()
	}
}
