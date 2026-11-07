package app

import (
	"crypto/x509"
	"net/http"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	"netease-music-mygo/internal/vcp"
)

const stationOriginTrustEnv = "FLASHMUSIC_ORIGIN_TRUST_FILE"

func stationOriginTrustFile() string {
	if path, present := os.LookupEnv(stationOriginTrustEnv); present {
		return path
	}
	return stationOriginRegisteredTrustFile()
}

type stationOriginConfig struct {
	trust       vcp.OriginPlaybackTrust
	deviceDir   string
	roots       *x509.CertPool
	mediaClient *http.Client
}

var stationPlaybackAdapter = func() (*vcp.StationAdapter, error) {
	return vcp.NewStationAdapter(vcp.StationAdapterOptions{BaseURL: vcp.GetStationEndpoint(), TrustedOrigin: vcp.OriginStationOrigin})
}
var stationOriginNativeConfig = func() (stationOriginConfig, error) {
	trust, err := vcp.LoadOriginPlaybackTrust(stationOriginTrustFile())
	if err != nil {
		return stationOriginConfig{}, err
	}
	dir, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		return stationOriginConfig{}, err
	}
	return stationOriginConfig{trust: trust, deviceDir: filepath.Join(dir, "FlashMusic", "origin-devices"), mediaClient: &http.Client{}}, nil
}
var stationOriginLoadDocument = func(page *mygo.Page) error {
	return page.LoadURL(vcp.OriginPlayerDocument)
}

var stationOriginMount func(*app, *vcp.NativeOriginPlayback, uint64) error

func init() {
	stationOriginMount = func(a *app, p *vcp.NativeOriginPlayback, generation uint64) error {
		return a.mountStationOrigin(p, generation)
	}
}
