//go:build !darwin

// The resize-lag host is macOS only (main.go).
package main

import "fmt"

func main() { fmt.Println("resizelag host: macOS only") }
