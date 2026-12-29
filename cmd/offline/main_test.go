package main

import (
	"strings"
	"testing"

	"queueweave/internal/desk"
)

func TestBundle(t *testing.T) {
	html, err := assemble(string(desk.Asset("index.html")), string(desk.Asset("app.css")), string(desk.Asset("app.js")), []byte("class Go{}"), []byte("test license"), []byte("\x00asm"))
	if err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"<style>", "class Go{}", "test license", "window.qwWasm='AGFzbQ=='", "queueWeaveReplay", "azure-later"} {
		if !strings.Contains(html, needle) {
			t.Fatalf("missing %q", needle)
		}
	}
	if strings.Contains(html, `src="app.js"`) || strings.Contains(html, `href="app.css"`) {
		t.Fatal("bundle still needs local assets")
	}
}

func TestBundleRejectsInvalidParts(t *testing.T) {
	src := string(desk.Asset("index.html"))
	for _, test := range [][6]string{
		{"", "css", "js", "runtime", "notice", "\x00asm"},
		{src + src, "css", "js", "runtime", "notice", "\x00asm"},
		{src, "css", "js", "runtime", "notice", "bad wasm"},
		{src, "</sTyLe>", "js", "runtime", "notice", "\x00asm"},
		{src, "css", "</script>", "runtime", "notice", "\x00asm"},
		{src, "css", "js", "</Script>", "notice", "\x00asm"},
		{src, "css", "js", "runtime", "*/", "\x00asm"},
	} {
		got, err := assemble(test[0], test[1], test[2], []byte(test[3]), []byte(test[4]), []byte(test[5]))
		if err == nil || got != "" {
			t.Fatal("unsafe or incomplete bundle")
		}
	}
}
