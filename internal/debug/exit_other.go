//go:build !linux

package debug

// exitCatches is empty: exits cannot be caught on this OS yet.
var exitCatches []exitCatch
