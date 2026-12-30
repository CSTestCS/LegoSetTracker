package main

import "errors"

// On Android the window and links belong to the Java side in android/.

func firstInstance() bool { return true }

func openExternal(string) error { return errors.New("not available") }

func showError(string) {}

func showWindow(_, _ string) {}
