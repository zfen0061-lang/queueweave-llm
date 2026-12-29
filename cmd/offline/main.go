// Command offline builds one self-contained experiment page. Run at the module root.
package main

import (
	"bytes"
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"queueweave/internal/desk"
)

func main() {
	out := flag.String("out", "QueueWeave.html", "output HTML path")
	flag.Parse()
	if err := build(*out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func build(path string) error {
	tmp, err := os.MkdirTemp("", "queueweave-browser-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	bin := filepath.Join(tmp, "engine.wasm")
	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", bin, "./cmd/browser")
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "CGO_ENABLED=0")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err = cmd.Run(); err != nil {
		return err
	}
	wasm, err := os.ReadFile(bin)
	if err != nil {
		return err
	}
	goroot := runtime.GOROOT()
	support, err := os.ReadFile(filepath.Join(goroot, "lib", "wasm", "wasm_exec.js"))
	if os.IsNotExist(err) {
		support, err = os.ReadFile(filepath.Join(goroot, "misc", "wasm", "wasm_exec.js"))
	}
	if err != nil {
		return err
	}
	license, err := os.ReadFile(filepath.Join(goroot, "LICENSE"))
	if err != nil {
		return err
	}
	src, err := assemble(string(desk.Asset("index.html")), string(desk.Asset("app.css")), string(desk.Asset("app.js")), support, license, wasm)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(src), 0644); err != nil {
		return err
	}
	fmt.Printf("Wrote %s (%d bytes, Go engine %d bytes)\n", path, len(src), len(wasm))
	return nil
}

func assemble(src, css, js string, support, license, wasm []byte) (string, error) {
	const styleTag = `<link rel="stylesheet" href="app.css">`
	const scriptTag = `<script src="app.js"></script>`
	if strings.Count(src, styleTag) != 1 || strings.Count(src, scriptTag) != 1 {
		return "", fmt.Errorf("asset markers do not match")
	}
	if !bytes.HasPrefix(wasm, []byte("\x00asm")) || len(support) == 0 || len(license) == 0 || js == "" || css == "" {
		return "", fmt.Errorf("missing or malformed offline assets")
	}
	if strings.Contains(strings.ToLower(js), "</script") || bytes.Contains(bytes.ToLower(support), []byte("</script")) || strings.Contains(strings.ToLower(css), "</style") || bytes.Contains(license, []byte("*/")) || bytes.Contains(bytes.ToLower(license), []byte("</script")) {
		return "", fmt.Errorf("unsafe inline end tag")
	}
	embedded := "<script>\n/* Go's WebAssembly runtime and standard library\n" + string(license) + "*/\n" + string(support) +
		"\nwindow.qwWasm='" + base64.StdEncoding.EncodeToString(wasm) + "';\n</script>\n<script>\n" + js + "\n</script>"
	src = strings.Replace(src, styleTag, "<style>\n"+css+"\n</style>", 1)
	src = strings.Replace(src, scriptTag, embedded, 1)
	return src, nil
}
