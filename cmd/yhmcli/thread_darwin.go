package main

import "runtime"

// AppKit must be initialized on the process's original thread.
func init() { runtime.LockOSThread() }
