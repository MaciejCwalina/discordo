package main

import "sync"

// sidebarModels holds each chatUI's sidebar model until chatUI gets a field
// of its own for it. This is a stopgap so the sidebar builds without
// editing chat.go; the integrator replaces this file's accessor with one
// returning a chatUI field.
var sidebarModels sync.Map

// sidebarModel returns the UI's sidebar model, creating it and attaching
// it to the gateway on first use.
func (ui *chatUI) sidebarModel() *sidebarModel {
	value, ok := sidebarModels.Load(ui)
	if !ok {
		value, _ = sidebarModels.LoadOrStore(ui, newSidebarModel())
	}

	model := value.(*sidebarModel)
	model.attach(ui)

	return model
}
