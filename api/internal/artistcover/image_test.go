package artistcover

import (
	"path/filepath"
	"testing"
)

func TestLocalFile(t *testing.T) {
	dir := "/data/covers"
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"/covers/artistas/panda/0123456789abcdef.webp", filepath.Join(dir, "artistas", "panda", "0123456789abcdef.webp"), true},
		{"/covers/artistas/panda/cover.webp", filepath.Join(dir, "artistas", "panda", "cover.webp"), true},
		{"/static/images/logotipo.svg", "", false},
		{"/covers/abc.jpg", "", false},
		{"/covers/artistas/../../etc/passwd", "", false},
		{"https://cdn-images.dzcdn.net/x.jpg", "", false},
	}
	for _, c := range cases {
		got, ok := LocalFile(dir, c.in)
		if ok != c.ok || got != c.want {
			t.Errorf("LocalFile(%q) = %q, %v; quer %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}
