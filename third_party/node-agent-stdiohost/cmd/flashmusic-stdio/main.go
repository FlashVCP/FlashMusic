package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"flashvcp.local/node-agent-stdiohost"
)

func main() {
	args := os.Args[1:]
	values := map[string]string{}
	for len(args) > 0 {
		if len(args) < 2 || args[0] == "" || args[0][0] != '-' || args[0] == "--" { fatal("FLASHMUSIC_STDIO_ARGS_INVALID") }
		key := args[0]; value := args[1]; args = args[2:]
		if key != "--agent" && key != "--root" && key != "--host-version" && key != "--source" && key != "--channel" { fatal("FLASHMUSIC_STDIO_ARGS_INVALID") }
		if _, exists := values[key]; exists || value == "" { fatal("FLASHMUSIC_STDIO_ARGS_INVALID") }
		values[key] = value
	}
	for _, key := range []string{"--agent", "--root", "--host-version", "--source", "--channel"} { if values[key] == "" { fatal("FLASHMUSIC_STDIO_ARGS_INVALID") } }
	if !filepath.IsAbs(values["--agent"]) || !filepath.IsAbs(values["--root"]) { fatal("FLASHMUSIC_STDIO_ARGS_INVALID") }
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second); defer cancel()
	receipt, err := stdiohost.Run(ctx, values["--agent"], values["--root"], stdiohost.HostContext{
		HostAppID: "flashmusic-desktop", HostVersion: values["--host-version"], EcosystemSourceID: values["--source"], ChannelID: values["--channel"],
	})
	if err != nil { fatal(err.Error()) }
	if err := json.NewEncoder(os.Stdout).Encode(receipt); err != nil { fatal("FLASHMUSIC_STDIO_OUTPUT_FAILED") }
}

func fatal(message string) {
	if message == "" { message = "FLASHMUSIC_STDIO_FAILED" }
	fmt.Fprintln(os.Stderr, message)
	os.Exit(1)
}
