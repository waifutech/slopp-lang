//go:build !unix

package slopp

import "os/exec"

func killGroupOnCancel(cmd *exec.Cmd) {}

func killGroup(cmd *exec.Cmd) {}
