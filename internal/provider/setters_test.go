package provider

// One thing of a provider or a model at a time, as providertest sets them
// for other packages' tests, which this package can't import.

func SetModelAPI(ref, api string) error { return touchedIf(setModelAPI(ref, api)) }

func SetModelFastOffered(ref string, on bool) error {
	return touchedIf(setModelFastOffered(ref, on))
}

func SetModelHeaders(ref string, h map[string]string) error {
	_, err := setModelHeaders(ref, h)
	return err
}

func SetModelKind(ref, kind string) error {
	_, err := setModelKind(ref, kind)
	return err
}

func SetModelProxy(ref, v string) error {
	_, err := setModelProxy(ref, v)
	return err
}

func SetModelUpstream(ref, slug string) error {
	_, err := setModelUpstream(ref, slug)
	return err
}

func SetModelSpec(ref string, c SpecChange) error {
	_, err := ChangeModelSpec(ref, c)
	return err
}

func SetFastPick(agent, id string, fast bool) error {
	tier := ""
	if fast {
		tier = "priority"
	}
	return SetFastTier(agent, id, tier)
}

func SetCodexCredits(user string, on bool) error {
	if on {
		return SetCodexCreditsMode(user, CreditsOn)
	}
	return SetCodexCreditsMode(user, CreditsOff)
}

func SetPlainNames(on bool) error {
	if on {
		return SetSuffixMode(SuffixOff)
	}
	return SetSuffixMode(SuffixOn)
}

func SetNativeCompaction(id string, on bool) error {
	p, err := Find(id)
	if err != nil {
		return err
	}
	p.NativeCompaction = on
	return Save(*p)
}
