//go:build !linux || android

package main

import gioapp "gioui.org/app"

type windowIconSetter struct{}

func (*windowIconSetter) apply(gioapp.ViewEvent) {}
