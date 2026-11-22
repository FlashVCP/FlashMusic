package app

import "testing"

func TestOfficialDramaCoverCacheSurvivesSignatureRenewal(t *testing.T) {
	base := "https://p3-reading-sign.fqnovelpic.com/novel-pic/cover~tplv-test.image"
	before := base + "?lk3s=sample&x-expires=123&x-signature=old"
	after := base + "?x-signature=new&lk3s=sample&x-expires=456"
	if urlCachePath(before) != urlCachePath(after) {
		t.Fatal("renewing the cover URL signature misses the persisted image")
	}
	if urlCachePath(before) == urlCachePath(base+"?lk3s=another&x-expires=123&x-signature=old") {
		t.Fatal("different image variants must have distinct cache keys")
	}
	unrelated := "https://example.com/novel-pic/cover"
	if urlCachePath(unrelated+"?x-signature=old") == urlCachePath(unrelated+"?x-signature=new") {
		t.Fatal("other hosts must retain the complete cache key")
	}
}
