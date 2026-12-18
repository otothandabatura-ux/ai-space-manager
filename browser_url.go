package main

import "strings"

// browserURLAllowed limits ShellExecuteW to the local manager origin only.
func browserURLAllowed(url string) bool {
	return strings.HasPrefix(url, "http://127.0.0.1:")
}
