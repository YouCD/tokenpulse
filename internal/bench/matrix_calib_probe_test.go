package bench

import "testing"

// TestIsParamRejection pins the #11 capability-probe rejection codes: 400 and
// 422 mean "param not supported" and lock the capability off. 404 means
// "route/model not found" — it says nothing about param support, so it must NOT
// lock (a false lock would silently disable echo/thinking for the whole run).
func TestIsParamRejection(t *testing.T) {
	if !isParamRejection(400) || !isParamRejection(422) {
		t.Error("400 and 422 are param rejections")
	}
	if isParamRejection(404) {
		t.Error("404 must NOT be a param rejection (route/model not found)")
	}
	if isParamRejection(200) || isParamRejection(500) || isParamRejection(0) {
		t.Error("200/500/0 are not param rejections")
	}
}
