package mcpbridge

import "io"

// Serve is `magpie mcp <name>` without arguments, served on in and out as
// the command serves its stdin and stdout, as if started in wd, until in
// ends: nil for a name it isn't. magpie's own MCP router runs these in its
// own process (library's dialStdio): each passes every call on to this
// computer's gateway, and a program each, five on a test Mac, took 10-11
// MB of footprint apiece for that.
func Serve(name string) func(in io.Reader, out io.Writer, wd string) error {
	if name == "settings" {
		return func(in io.Reader, out io.Writer, _ string) error { return serveSettings(in, out, gatewayBase()) }
	}
	return nil
}
