//go:build !linux

package main

func udpQueue() (M, int) { return nil, 0 }
