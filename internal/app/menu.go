package app

import "github.com/wailsapp/wails/v3/pkg/application"

// commandEvent is the window event that carries a menu command. Its payload
// is the command's name, and the window decides what the command does.
const commandEvent = "relay:command"

// appMenu is Relay's menu bar. The menu owns the accelerators for these
// commands, so the window must not also handle them.
func appMenu(app *application.App) *application.Menu {
	command := func(name string) func(*application.Context) {
		return func(*application.Context) { app.Event.Emit(commandEvent, name) }
	}
	menu := application.NewMenu()

	relay := menu.AddSubmenu("Relay")
	relay.Add("About Relay").OnClick(command("about"))
	relay.AddSeparator()
	relay.Add("Settings...").SetAccelerator("cmd+,").OnClick(command("settings"))
	relay.Add("Check for Updates...").OnClick(command("check-updates"))
	relay.AddSeparator()
	relay.AddRole(application.Hide)
	relay.AddRole(application.HideOthers)
	relay.AddRole(application.UnHide)
	relay.AddSeparator()
	relay.AddRole(application.Quit)

	file := menu.AddSubmenu("File")
	file.Add("New Session").SetAccelerator("cmd+n").OnClick(command("new-session"))
	file.Add("New Workspace").SetAccelerator("cmd+shift+n").OnClick(command("new-workspace"))
	file.AddSeparator()
	file.AddRole(application.CloseWindow)

	edit := menu.AddSubmenu("Edit")
	edit.AddRole(application.Undo)
	edit.AddRole(application.Redo)
	edit.AddSeparator()
	edit.AddRole(application.Cut)
	edit.AddRole(application.Copy)
	edit.AddRole(application.Paste)
	edit.AddRole(application.SelectAll)

	view := menu.AddSubmenu("View")
	view.Add("Toggle Inspector").SetAccelerator("cmd+i").OnClick(command("toggle-inspector"))
	view.Add("Focus View").SetAccelerator("cmd+shift+f").OnClick(command("toggle-focus"))
	view.Add("Find in Session").SetAccelerator("cmd+f").OnClick(command("find"))
	view.AddSeparator()
	view.Add("Previous Session").SetAccelerator("cmd+[").OnClick(command("previous-session"))
	view.Add("Next Session").SetAccelerator("cmd+]").OnClick(command("next-session"))
	view.AddSeparator()
	view.Add("Search Sessions").SetAccelerator("cmd+k").OnClick(command("search"))
	view.AddSeparator()
	view.AddRole(application.ToggleFullscreen)

	window := menu.AddSubmenu("Window")
	window.AddRole(application.Minimise)
	window.AddRole(application.Zoom)
	return menu
}
