package app

import (
	"strings"
	"testing"
)

func TestCleanM3U8Ads(t *testing.T) {
	raw := `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-TARGETDURATION:10
#EXTINF:5.0,
https://cdn.example.com/movie/seg0.ts
#EXTINF:5.0,
https://cdn.example.com/movie/seg1.ts
#EXTINF:5.0,
https://cdn.example.com/movie/seg2.ts
#EXTINF:5.0,
https://cdn.example.com/movie/seg3.ts
#EXTINF:5.0,
https://cdn.example.com/movie/seg4.ts
#EXTINF:5.0,
https://cdn.example.com/movie/seg5.ts
#EXTINF:5.0,
https://cdn.example.com/movie/seg6.ts
#EXTINF:5.0,
https://cdn.example.com/movie/seg7.ts
#EXTINF:5.0,
https://cdn.example.com/movie/seg8.ts
#EXTINF:5.0,
https://cdn.example.com/movie/seg9.ts
#EXTINF:5.0,
https://cdn.example.com/movie/seg10.ts
#EXTINF:5.0,
https://cdn.example.com/movie/seg11.ts
#EXT-X-DISCONTINUITY
#EXTINF:4.0,
https://ads.other.com/ad/promo0.ts
#EXTINF:4.0,
https://ads.other.com/ad/promo1.ts
#EXT-X-DISCONTINUITY
#EXTINF:5.0,
https://cdn.example.com/movie/seg12.ts
#EXT-X-ENDLIST
`
	cleaned := cleanM3U8Ads("https://cdn.example.com/movie/index.m3u8", raw)
	if strings.Contains(cleaned, "promo0.ts") || strings.Contains(cleaned, "promo1.ts") {
		t.Fatalf("expected ad segments to be stripped, got:\n%s", cleaned)
	}
	if !strings.Contains(cleaned, "seg0.ts") || !strings.Contains(cleaned, "seg12.ts") {
		t.Fatalf("expected movie segments to remain, got:\n%s", cleaned)
	}
}
