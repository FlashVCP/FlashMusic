//go:build windows && fm_origin_acceptance

package app

import (
	"fmt"
	"os"
	"testing"

	"github.com/egoist/mygo"
)

// The acceptance binary owns a separate MyGo event loop and temporary profile.
func TestMain(m *testing.M) {
	if os.Getenv("FLASHMUSIC_ORIGIN_ACCEPTANCE") != "1" {
		os.Exit(m.Run())
	}
	if os.Getenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS") != "" {
		fmt.Fprintln(os.Stderr, "native origin acceptance refuses WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS")
		os.Exit(1)
	}
	profile, err := os.MkdirTemp("", "flashmusic-origin-acceptance-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "temporary profile:", err)
		os.Exit(1)
	}
	mygo.App.SetName("FlashMusic Origin Acceptance")
	mygo.App.SetPath(mygo.PathUserData, profile)
	mygo.App.OnWindowAllClosed(func() {})
	code := 1
	mygo.App.WhenReady(func() {
		go func() {
			code = m.Run()
			mygo.App.Quit()
		}()
	})
	if err := mygo.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "native event loop:", err)
		code = 1
	}
	if err := os.RemoveAll(profile); err != nil {
		fmt.Fprintln(os.Stderr, "temporary profile retained:", profile, err)
	}
	os.Exit(code)
}
