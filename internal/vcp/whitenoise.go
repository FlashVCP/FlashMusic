package vcp

import (
	"encoding/binary"
	"math"
	"math/rand"
	"net/http"
	"time"
)

func writeWAVStreamHeader(w http.ResponseWriter, sampleRate int) {
	var hdr [44]byte
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], 0x7fffffff)
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16)
	binary.LittleEndian.PutUint16(hdr[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(hdr[22:24], 1) // Mono
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(hdr[28:32], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(hdr[32:34], 2)  // BlockAlign
	binary.LittleEndian.PutUint16(hdr[34:36], 16) // BitsPerSample
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], 0x7ffffff0)
	_, _ = w.Write(hdr[:])
}

// handleWhiteNoiseStream synthesizes endless real-time ambient/white-noise PCM WAV streams.
func (s *LocalStreamServer) handleWhiteNoiseStream(w http.ResponseWriter, r *http.Request) {
	scene := r.URL.Query().Get("scene")
	const sampleRate = 44100
	const chunkSamples = 2205 // 50ms chunks

	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	writeWAVStreamHeader(w, sampleRate)
	if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	}

	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	buf := make([]byte, chunkSamples*2)

	// Paul Kellet pink noise state & brown noise integrator
	var b0, b1, b2, b3, b4, b5, b6 float64
	var brown, prevSample, lp, lp2 float64
	var dropAmp, crackleAmp, thunderAmp float64
	var sampleIdx uint64

	ticker := time.NewTicker(45 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		default:
		}

		for i := 0; i < chunkSamples; i++ {
			white := rng.Float64()*2 - 1
			// Pink noise filter
			b0 = 0.99886*b0 + white*0.0555179
			b1 = 0.99332*b1 + white*0.0750759
			b2 = 0.96900*b2 + white*0.1538520
			b3 = 0.86650*b3 + white*0.3104856
			b4 = 0.55000*b4 + white*0.5329522
			b5 = -0.7616*b5 - white*0.0168980
			pink := (b0 + b1 + b2 + b3 + b4 + b5 + b6 + white*0.5362) * 0.11
			b6 = white * 0.115926

			// Brown noise integrator
			brown = (brown + 0.02*white) / 1.02
			brownOut := brown * 3.2

			var out float64
			t := float64(sampleIdx) / float64(sampleRate)

			switch scene {
			case "ocean":
				wave := 0.5 + 0.5*math.Sin(2*math.Pi*0.11*t)
				surf := 0.25 + 0.75*math.Pow(wave, 1.8)
				out = (brownOut*0.65 + pink*0.45) * surf * 0.65
			case "brown":
				out = brownOut * 0.55
			case "wind":
				breeze := 0.45 + 0.55*(0.5+0.5*math.Sin(2*math.Pi*0.08*t)*math.Sin(2*math.Pi*0.03*t+0.7))
				lp = lp*0.88 + pink*0.12
				out = (lp*1.6 + brownOut*0.25) * breeze * 0.7
			case "fire":
				if rng.Intn(2800) == 0 {
					crackleAmp = 0.4 + rng.Float64()*0.5
				}
				crackleAmp *= 0.985
				out = brownOut*0.5 + crackleAmp*(white*0.4)
			case "thunder":
				// Heavy rain + periodic deep distant thunder rumbles
				if rng.Intn(260) == 0 {
					dropAmp = 0.22 + rng.Float64()*0.25
				}
				dropAmp *= 0.990
				if rng.Intn(sampleRate*7) == 0 {
					thunderAmp = 0.85 + rng.Float64()*0.35
				}
				thunderAmp *= 0.999935
				lp = lp*0.97 + brownOut*0.03
				hp := pink - prevSample*0.45
				prevSample = pink
				out = (pink*0.5 + hp*0.25 + dropAmp*white*0.35)*0.48 + lp*thunderAmp*0.95
			case "stream":
				// Bubbly mountain brook: dual LFO-modulated band-pass noise + light water sparkles
				ripple1 := 0.6 + 0.4*math.Sin(2*math.Pi*1.7*t+0.3*math.Sin(2*math.Pi*0.25*t))
				ripple2 := 0.6 + 0.4*math.Sin(2*math.Pi*2.9*t)
				lp = lp*0.72 + pink*0.28
				lp2 = lp2*0.90 + lp*0.10
				band := lp - lp2
				if rng.Intn(180) == 0 {
					dropAmp = 0.15 + rng.Float64()*0.20
				}
				dropAmp *= 0.985
				out = (band*1.8*ripple1 + pink*0.28*ripple2 + dropAmp*white*0.22) * 0.65
			case "night":
				// Quiet night breeze + soft 4.2kHz cricket chirps
				lp = lp*0.93 + pink*0.07
				chirpCycle := math.Mod(t, 1.4)
				cricket := 0.0
				if chirpCycle < 0.36 {
					pulse := math.Mod(chirpCycle, 0.09)
					if pulse < 0.045 {
						env := math.Sin(math.Pi * pulse / 0.045)
						cricket = env * math.Sin(2*math.Pi*4200*t) * 0.065
					}
				}
				out = lp*0.9 + brownOut*0.22 + cricket
			case "train":
				// Rhythmic "da-dum ... da-dum" railway cadence over warm cabin rumble
				beat := math.Mod(t, 1.15)
				clack := 0.0
				if (beat >= 0.00 && beat < 0.05) || (beat >= 0.16 && beat < 0.21) {
					clack = 0.24
				}
				lp = lp*0.92 + brownOut*0.08
				out = lp*0.65 + pink*0.16 + clack*brownOut*0.42
			case "rain":
				if rng.Intn(420) == 0 {
					dropAmp = 0.18 + rng.Float64()*0.22
				}
				dropAmp *= 0.992
				hp := pink - prevSample*0.4
				prevSample = pink
				out = (pink*0.55 + hp*0.28 + dropAmp*white*0.35) * 0.55
			default: // "pink"
				out = pink * 0.55
			}

			if out > 0.95 {
				out = 0.95
			} else if out < -0.95 {
				out = -0.95
			}
			binary.LittleEndian.PutUint16(buf[i*2:i*2+2], uint16(int16(out*32767)))
			sampleIdx++
		}

		if _, err := w.Write(buf); err != nil {
			return
		}
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}
