//go:build windows

package main

import "errors"

var errNoRemoteAttach = errors.New("showing another machine's agent in this terminal isn't available on Windows yet: open it on its machine")

func rawTerminal() (func(), error) { return nil, errNoRemoteAttach }

func termSize() (int, int) { return 80, 24 }

func watchSize() (<-chan [2]int, func()) { return make(chan [2]int), func() {} }
