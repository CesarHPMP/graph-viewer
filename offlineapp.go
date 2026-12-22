package main

import "github.com/CesarHPMP/graph-viewer/internal/offline"

// Offline reports whether offline mode is on.
func (a *App) Offline() bool { return offline.On() }

// SetOffline turns offline mode on or off: while on, nothing but this
// computer and the local network is contacted. The page logs the change: at
// start, the case it belongs to isn't open yet.
func (a *App) SetOffline(on bool) bool {
	offline.Set(on)
	return offline.On()
}
