package desktop

import (
	"context"
	"strings"
	"time"

	"github.com/AMohamed0/relay/internal/autopilot"
	"github.com/AMohamed0/relay/internal/usage"
)

// Route is one kind of work and the models that may take it, in order.
type Route struct {
	// Role is the kind of work: Plan, Hard, Feature, Quick or Review.
	Role   string       `json:"role"`
	Hint   string       `json:"hint"`
	Models []RouteModel `json:"models"`
}

// RouteModel is one model on a route, with what is left for it to work with.
type RouteModel struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	// Version is the tool's own name for the version that would take the
	// work, such as "Fable 5.2". Empty while the tool has not said.
	Version string `json:"version"`
	// Next marks the model that would take new work of this kind now.
	Next bool `json:"next"`
	// Known is false when the provider has no verified reading: Left, Low
	// and Blocked then say nothing, and the window shows no number.
	Known   bool    `json:"known"`
	Left    float64 `json:"left"`
	Low     bool    `json:"low"`
	Blocked bool    `json:"blocked"`
}

// AutopilotStep is one thing Relay did in a workspace without asking.
type AutopilotStep struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
	AtMs int64  `json:"atMs"`
}

// Autopilot shows the routing and switches it on or off for a workspace.
type Autopilot struct {
	Backend *Backend
}

// Routes returns who does what, with the allowance each model has now.
func (a *Autopilot) Routes(ctx context.Context) ([]Route, error) {
	readings, err := a.Backend.Store.Usage(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	standings := usage.Standings(readings, now)
	out := make([]Route, 0, len(autopilot.Roles()))
	for _, role := range autopilot.Roles() {
		name := string(role)
		route := Route{Role: strings.ToUpper(name[:1]) + name[1:], Hint: autopilot.Hint(role)}
		// An error here means every model is blocked, so none is next.
		next, _ := autopilot.PickAmong(role, standings, "", a.Backend.Launcher.Installed)
		for _, model := range autopilot.Route(role) {
			allowance := autopilot.AllowanceOf(model, standings)
			if list, found, err := a.Backend.Store.Models(ctx, model.Provider); err == nil && found {
				model = autopilot.WithVersion(model, list.Models)
			}
			route.Models = append(route.Models, RouteModel{
				Name: model.Name, Provider: model.Provider, Version: model.Label, Next: model.Name == next.Name,
				Known: allowance.Known, Left: allowance.Left, Blocked: allowance.Blocked,
				Low: allowance.Known && !allowance.Blocked && allowance.Left <= 10,
			})
		}
		out = append(out, route)
	}
	return out, nil
}

// Set turns Autopilot on or off for a workspace and returns the workspace.
func (a *Autopilot) Set(ctx context.Context, workspace string, on bool) (Workspace, error) {
	if err := a.Backend.Store.SetAutopilot(ctx, workspace, on); err != nil {
		return Workspace{}, err
	}
	changed, err := a.Backend.Store.Workspace(ctx, workspace)
	if err != nil {
		return Workspace{}, err
	}
	if a.Backend.SettingsChanged != nil {
		a.Backend.SettingsChanged()
	}
	return shown(changed), nil
}

// SetGates updates per-workspace automatic review and security gate toggles
// and returns the workspace.
func (a *Autopilot) SetGates(ctx context.Context, workspace string, autoReview, autoSecurity bool) (Workspace, error) {
	if err := a.Backend.Store.SetAutopilotGates(ctx, workspace, autoReview, autoSecurity); err != nil {
		return Workspace{}, err
	}
	changed, err := a.Backend.Store.Workspace(ctx, workspace)
	if err != nil {
		return Workspace{}, err
	}
	if a.Backend.SettingsChanged != nil {
		a.Backend.SettingsChanged()
	}
	return shown(changed), nil
}

// Steps returns what Relay did in a workspace without asking, today.
func (a *Autopilot) Steps(ctx context.Context, workspace string) ([]AutopilotStep, error) {
	now := time.Now()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	steps, err := a.Backend.Store.Steps(ctx, workspace, midnight)
	if err != nil {
		return nil, err
	}
	out := make([]AutopilotStep, 0, len(steps))
	for _, step := range steps {
		out = append(out, AutopilotStep{Kind: step.Kind, Text: step.Text, AtMs: step.At.UnixMilli()})
	}
	return out, nil
}
