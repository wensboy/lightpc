package config

// Value is one command:flag:value entry.
type Value struct {
	Type    string `json:"type"`
	Default any    `json:"default"`
}

// Flag is one command:flag entry.
type Flag struct {
	Name       string   `json:"name"`
	Key        string   `json:"key"`
	Usage      string   `json:"usage"`
	Required   bool     `json:"required"`
	Hidden     bool     `json:"hidden"`
	Deprecated bool     `json:"deprecated"`
	Local      bool     `json:"local"`
	OnlyOnce   bool     `json:"onlyOnce"`
	Aliases    []string `json:"aliases"`
	Value      Value    `json:"value"`
}

// Command is one top level command.
type Command struct {
	Name        string     `json:"name"`
	Key         string     `json:"key"`
	Usage       string     `json:"usage"`
	UsageText   string     `json:"usageText"`
	Description string     `json:"description"`
	Flags       []Flag     `json:"flags"`
	SubCommands []*Command `json:"subCommands"`
}

// Cli is the whole command document.
type Cli struct {
	Version     string  `json:"version"`
	Description string  `json:"description"`
	Command     Command `json:"command"`
}
