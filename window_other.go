//go:build !windows && !android

package main

import (
	"fmt"
	"os"
	"os/exec"
)

// The released desktop application is Windows only; this keeps development and tests
// possible elsewhere by using the default browser as the window.

func firstInstance() bool { return true }

func openExternal(u string) error { return exec.Command("xdg-open", u).Start() }

func showError(msg string) { fmt.Fprintln(os.Stderr, msg) }

func showWindow(u, _ string) {
	fmt.Println(u)
	openExternal(u)
	select {}
}
