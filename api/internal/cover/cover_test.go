package cover

import "testing"

func TestImageExtUsesContent(t *testing.T) {
	for data, want := range map[string]string{
		"\x89PNG\r\n\x1a\n": ".png",
		"\xff\xd8\xff\xe0":  ".jpg",
		`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`: "",
		"<html><script>alert(1)</script></html>":                      "",
	} {
		if got := imageExt([]byte(data)); got != want {
			t.Errorf("%.20q = %q, esperado %q", data, got, want)
		}
	}
}
