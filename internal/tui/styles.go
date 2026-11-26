package tui

import "github.com/charmbracelet/lipgloss"

var (
	// Calibrated Oscilloscope Bench palette (aligned with Web UI dark theme).
	purple    = lipgloss.Color("#818cf8")
	green     = lipgloss.Color("#34d399")
	cyan      = lipgloss.Color("#60a5fa")
	gray      = lipgloss.Color("#94a3b8")
	darkGray  = lipgloss.Color("#1e293b")
	lightGray = lipgloss.Color("#e2e8f0")

	logoStyle = lipgloss.NewStyle().
			Foreground(purple).
			Bold(true)

	subtitleStyle = lipgloss.NewStyle().
			Foreground(gray)

	headerBorder = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(purple).
			Padding(0, 2).
			MarginBottom(1)

	columnHeaderStyle = lipgloss.NewStyle().
				Foreground(lightGray).
				Bold(true)

	selectedRowStyle = lipgloss.NewStyle().
				Background(darkGray).
				Foreground(lightGray).
				Bold(true)

	normalRowStyle = lipgloss.NewStyle()

	activeIndicator = lipgloss.NewStyle().
			Foreground(green).
			Render("●")

	cursorIndicator = lipgloss.NewStyle().
			Foreground(purple).
			Bold(true).
			Render("▸")

	activeAndSelectedIndicator = lipgloss.NewStyle().Foreground(green).Render("●") +
		lipgloss.NewStyle().Foreground(purple).Bold(true).Render("▸")

	dimText = lipgloss.NewStyle().
		Foreground(gray)

	filterPrompt = lipgloss.NewStyle().
			Foreground(cyan).
			Bold(true)

	helpStyle = lipgloss.NewStyle().
			Foreground(gray)

	helpKeyStyle = lipgloss.NewStyle().
			Foreground(lightGray).
			Bold(true)

	newProjectStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(cyan).
			Padding(1, 2).
			Width(60)

	settingsStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(purple).
			Padding(1, 2).
			Width(40)

	warningStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#f87171")).
			Bold(true)
)
