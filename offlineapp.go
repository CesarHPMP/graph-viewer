package main

import "github.com/CesarHPMP/graph-viewer/internal/offline"

// Offline reports whether offline mode is on.
func (a *App) Offline() bool { return offline.On() }

// SetOffline turns offline mode on or off: while on, nothing but this
// computer and the local network is contacted. The change is logged.
func (a *App) SetOffline(on bool) bool {
	if offline.On() != on {
		offline.Set(on)
		a.LogStep("offline mode", map[string]any{"on": on})
	}
	return offline.On()
}
