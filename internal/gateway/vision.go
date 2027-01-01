package gateway

import (
	"fmt"

	"github.com/yetone/magpie/internal/provider"
)

// VisionAgent is the User-Agent of the descriptions magpie asks for.
const VisionAgent = "magpie-vision/1"

// textOnlyNote is what a request turned away for its image says of why
// magpie takes the model for text-only and where that is changed, so the
// reader turns on the model's switch rather than trying another model or
// reinstalling the agent (KimYx0207 on X, over mark_li21's Codex paste): the
// user's own answer, else what the provider's list says; for a group, that
// not all its members are marked as taking images.
func textOnlyNote(p provider.Provider, model string, group string) string {
	if group != "" {
		return fmt.Sprintf("; a group takes images when all its models do, and not every model in the group %s is marked as taking them: turn on Accepts images for one that does, in its provider's Model settings in MegaPie, or leave the others out of the group", group)
	}
	name := p.Name
	if name == "" {
		name = p.ID
	}
	if v, ok := provider.ImageOverride(p.ID, model); ok && !v {
		return fmt.Sprintf("; Accepts images is turned off for it in MegaPie, in Providers → %s → Model settings", name)
	}
	return fmt.Sprintf("; %s's model list marks it as not taking images: if it does, turn on Accepts images for it in MegaPie, in Providers → %s → Model settings", name, name)
}
