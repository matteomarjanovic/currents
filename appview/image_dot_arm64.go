package main

import "golang.org/x/sys/cpu"

func init() {
	if cpu.ARM64.HasASIMDDP {
		imageDot = imageDotARM
	}
}

//go:noescape
func imageDotARM(a, b *[768]int8) int32
