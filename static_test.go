package argeros

import (
	"io/fs"
	"testing"
)

func TestStaticHoldsTheHomePage(t *testing.T) {
	for _, name := range []string{"index.html", "assets/site.css", "assets/scene/scene.css"} {
		if _, err := fs.Stat(Static, name); err != nil {
			t.Errorf("Static is missing %s: %v", name, err)
		}
	}
}
