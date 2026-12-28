// Package workbench owns the Studio window's pane layout and keyboard focus.
package workbench

// Layout is the part of the workbench state kept across launches. The ratios
// describe the first pane of each split, not the clamped on-screen size.
type Layout struct {
	ProjectRatio  float32 `json:"project_ratio"`
	MainRatio     float32 `json:"main_ratio"`
	ProjectHidden bool    `json:"project_hidden"`
	ToolsHidden   bool    `json:"tools_hidden"`
	ActiveTool    string  `json:"active_tool"`
}

func DefaultLayout() Layout {
	return Layout{ProjectRatio: 0.22, MainRatio: 0.72, ActiveTool: "run"}
}

func (l Layout) Valid() bool {
	return l.ProjectRatio > 0 && l.ProjectRatio < 1 &&
		l.MainRatio > 0 && l.MainRatio < 1 && toolWithID(l.ActiveTool).id != ""
}
