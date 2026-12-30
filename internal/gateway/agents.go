package gateway

// Agents is the part of local agent configuration used by this server.
// Each server binds it before serving requests.
type Agents struct {
	Config        func(body []byte) (int, []byte)
	SharedModels  func() ([]byte, error)
	Doctor        func() []Finding
	DoctorModels  func() map[string]map[string]string
	SetToGroup    func(agent, gid string) bool
	SyncCatalog   func()
	desktopChecks desktopListChecks

	StandIn            func(agent, model string) string
	ClassifierStandIn  func(agent, model string) string
	ClaudeSubagent     func(agent string) string
	ClaudeCheckFor     func(transcript, cwd, tool string) (model, why string)
	DesktopListApplied func() bool

	CodexOwnOnly     func() bool
	CodexModelNow    func() string
	CodexDeskMissing func() bool

	OpenCodeModels func(client string, two bool, api string) (agent string, models []OpenCodeModel)
	ToolSearch
	AntigravityCatalog
	AgySaved func() (alias, start string)
}
