//go:build !windows || !amd64 || !flashmusic_local_node

package nodesession

import (
	"context"
	"errors"
)

const Available = false

func openAgent(context.Context, string, string) (agent, error) {
	return nil, errors.New("此构建未包含节点 SDK，请使用启用节点的 Windows x64 本地候选构建")
}
