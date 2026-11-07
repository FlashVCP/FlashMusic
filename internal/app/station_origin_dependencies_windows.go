//go:build windows

package app

import "golang.org/x/sys/windows/registry"

var stationOriginReadUserTrustFile = func() (string, uint32, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Environment`, registry.QUERY_VALUE)
	if err != nil {
		return "", 0, err
	}
	defer key.Close()
	return key.GetStringValue(stationOriginTrustEnv)
}

func stationOriginRegisteredTrustFile() string {
	path, kind, err := stationOriginReadUserTrustFile()
	if err != nil {
		return ""
	}
	switch kind {
	case registry.SZ:
		return path
	case registry.EXPAND_SZ:
		expanded, err := registry.ExpandString(path)
		if err == nil {
			return expanded
		}
	}
	return ""
}
