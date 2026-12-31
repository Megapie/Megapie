package gateway

import (
	"fmt"
	"net/http"

	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/provider"
)

// VisionAgent is the User-Agent of the descriptions magpie asks for.
const VisionAgent = "magpie-vision/1"

// blindTo is whether a describer is to describe images for pid/model: its
// list says it takes none (in), or says nothing and magpie counts it
// text-only — as agents were told before Vision had them told every model
// takes images (provider.Described): models.dev doesn't say it sees either.
//
// One that turned an image away since magpie started (sightRefused) is
// blind whatever its list or models.dev says: models.dev's DeepSeek-V4.1-
// Flash takes images, and a relay serving it with text only refused the
// image with a 400 that sent the request on to the same model at another
// provider, past the Image recognition model the user picked (xyenon).
func (s *Server) blindTo(pid, model string, in *bool) bool {
	if s.sightRefused(pid, model) {
		return true
	}
	if in != nil {
		return !*in
	}
	e, ok := provider.ServedEntryOf(pid + "/" + model)
	return ok && !e.Images
}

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

// imageRefusedWords are how a vendor turns away an image its model can't
// take: DeepSeek's 400 "Failed to deserialize the JSON body into the
// target type: messages[0]: unknown variant `image_url`, expected `text`"
// (and Responses' input_image, Messages' image, so spelt), OpenAI's
// "image_url is only supported by certain models", OpenRouter's "No
// endpoints found that support image input", vLLM's "is not a multimodal
// model", SiliconFlow's 20041 "The model is not a VLM (Vision Language
// Model)" (TeleAgent passes it on, Masiluna on Discord), and the plain
// "does not support image input" / "image input is not supported" /
// "不支持图片" of the rest.
var imageRefusedWords = lazyre.New("(?i)unknown variant [`'\"\\\\]*(?:image_url|input_image|image)\\b|image_url is only supported by certain models|no endpoints found that support image|not a multi-?modal model|not an? (?:vlm|vision[- ]language model)\\b|(?:does not|doesn't|do not|don't|cannot|can't|unable to) (?:support|accept|process|handle|take|read) (?:the )?(?:image|images|vision|multi-?modal)|\\b(?:image|images|vision|multi-?modal|image_url|input_image)(?: (?:input|inputs|content|parts?))? (?:is |are )?(?:not supported|unsupported|not enabled|not allowed)|不支持(?:图片|图像|多模态|视觉|识图)")

// imageRefused says a failure was the model turning the request's image
// away: what a describer fixes by describing it, not what another
// provider of the model should be sent instead (refuseSight).
func imageRefused(status int, words []byte) bool {
	switch status {
	case http.StatusBadRequest, http.StatusUnsupportedMediaType, http.StatusUnprocessableEntity:
	default:
		return false
	}
	return imageRefusedWords.Match(words)
}

// refuseSight records that pid's model turned an image away (Server.blind):
// each later image to it is described (blindTo) or, with nothing to
// describe it, sent only to a model that sees.
func (s *Server) refuseSight(pid, model string) { s.blind.Store(pid+"/"+model, true) }

// sightRefused is whether pid's model turned an image away (refuseSight).
func (s *Server) sightRefused(pid, model string) bool {
	_, ok := s.blind.Load(pid + "/" + model)
	return ok
}
