//go:build !windows

package main

import (
	"errors"
	"os"
)

const canElevate = false
const canWatch = false

func findGame() string                      { return os.Getenv("KML_GAME") }
func gameRunning() bool                     { return false }
func elevate(string, plan) (outcome, error) { return outcome{}, errors.New("not on Windows") }
func dataDir() string                       { return os.Getenv("KML_DATA") }
func shareDir() string                      { return os.Getenv("KML_DATA") + "/share" }
func openWindow(url string) error           { println(url); return nil }
func openPath(string) error                 { return nil }
func fatal(msg string)                      { println(msg); os.Exit(1) }
func claim(string) (bool, func())           { return true, func() {} }
func raise()                                {}
func registerLinks(string)                  {}
func watching() bool                        { return false }
func setWatch(string, bool) error           { return errors.New("not on Windows") }
func askUser(string) bool                   { return false }
func tellUser(string)                       {}
