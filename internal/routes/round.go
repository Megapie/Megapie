package routes

func Forget(pools ...string) {
	turns.Lock()
	defer turns.Unlock()
	if len(pools) == 0 {
		turns.m = map[string]int{}
	}
	for _, p := range pools {
		delete(turns.m, p)
	}
}
