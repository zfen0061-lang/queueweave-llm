//go:build js && wasm

// The in-browser lab runs the very same Go engine as the local CLI.
package main

import (
	"encoding/json"
	"fmt"
	"queueweave/internal/lab"
	"syscall/js"
)

func replay(this js.Value, args []js.Value) (result any) {
	defer func() {
		if r := recover(); r != nil {
			result = failure(fmt.Sprintf("engine failed: %v", r))
		}
	}()
	if (len(args) != 1 && len(args) != 2) || args[0].Type() != js.TypeString {
		return failure("expected one input string")
	}
	run := lab.ReplayJSON
	if len(args) == 2 {
		if args[1].Type() != js.TypeString || args[1].String() != "csv" {
			return failure("expected the csv format")
		}
		run = lab.ReplayCSV
	}
	output, err := run([]byte(args[0].String()))
	if err != nil {
		return failure(err.Error())
	}
	return string(output)
}
func failure(s string) string {
	b, _ := json.Marshal(map[string]string{"error": s})
	return string(b)
}
func main() {
	js.Global().Set("queueWeaveReplay", js.FuncOf(replay))
	select {}
}
