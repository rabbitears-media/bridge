package webui_test

import (
	"io/fs"
	"testing"

	"github.com/rabbitears-media/bridge/bridge/internal/webui"
)

func TestSiteRootOpens(t *testing.T) {
	if _, err := fs.ReadDir(webui.Site(), "."); err != nil {
		t.Fatal(err)
	}
}
