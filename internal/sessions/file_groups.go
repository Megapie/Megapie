package sessions

import (
	"hash/maphash"
)

// fileGroups are files by session, each session's in the files' order. A
// session of one file, as most are, is a slice of the files themselves:
// byKey copies every file. So the files are only read, and a session of
// more has a copy of its own, in order (sortSessionFiles).
type fileGroups struct {
	at    map[string]int32 // where in lists a session is, by its key
	lists [][]file
}

func groupFiles(files []file) fileGroups {
	g := fileGroups{at: make(map[string]int32, len(files))}
	in := make([]int32, len(files)) // each file's session
	var n []int32                   // how many files each session has
	for i := range files {
		at, ok := g.at[files[i].key]
		if !ok {
			at = int32(len(n))
			if n == nil {
				n = make([]int32, 0, len(files))
			}
			n = append(n, 0)
			g.at[files[i].key] = at
		}
		n[at]++
		in[i] = at
	}
	many := 0
	for _, c := range n {
		if c > 1 {
			many += int(c)
		}
	}
	g.lists = make([][]file, len(n))
	room := make([]file, many)
	for i := range files {
		at := in[i]
		if n[at] == 1 {
			g.lists[at] = files[i : i+1 : i+1]
			continue
		}
		if g.lists[at] == nil {
			g.lists[at] = room[:0:n[at]]
			room = room[n[at]:]
		}
		g.lists[at] = append(g.lists[at], files[i])
	}
	for _, fs := range g.lists {
		if len(fs) > 1 {
			sortSessionFiles(fs)
		}
	}
	return g
}

// ccFamilyMemo is what ccFamily last said of a few lists of files, by what
// it judged them by (ccFamilySum): the management page and each poll of
// Sessions ask it of every Claude Code file two or three times over while
// none of them has changed. The maps are shared: they are only read. Under
// mu; the last asked is first.
var ccFamilyMemo []ccFamilySaid

const ccFamilyMemoSize = 4

type ccFamilySaid struct {
	sum              ccFamilySum
	copies, branches map[string]string
}

// ccFamilySum names a list of files by all that ccFamily judges them by:
// each Claude Code main file's place, change and first and last message.
// The day is in it, as what is kept on disk is marked used by the day.
type ccFamilySum struct {
	hash  uint64
	files int
	size  int64
	day   int64
}

var ccFamilySeed = maphash.MakeSeed()

func ccFamilySumOf(files []file) ccFamilySum {
	s := ccFamilySum{day: ccToday()}
	var h maphash.Hash
	h.SetSeed(ccFamilySeed)
	word := func(v string) {
		h.WriteString(v)
		h.WriteByte(0)
	}
	num := func(v int64) { maphash.WriteComparable(&h, v) }
	for i := range files {
		f := &files[i]
		if !f.main || !parserFor(f.agent).claude {
			continue
		}
		st := cache[f.path]
		if st == nil {
			continue
		}
		m := st.more()
		if m.Root == "" || m.Leaf == "" {
			continue
		}
		s.files++
		s.size += f.size
		word(f.key)
		word(f.path)
		word(m.Root)
		word(m.Leaf)
		num(f.size)
		num(f.mod.UnixNano())
		num(st.Start.UnixNano())
		num(int64(len(m.Compacts)))
		for _, c := range m.Compacts {
			word(c)
		}
	}
	s.hash = h.Sum64()
	return s
}

// ccFamily is ccFamilyJudged, kept while none of the files changes.
func ccFamily(files []file) (copies, branches map[string]string) {
	sum := ccFamilySumOf(files)
	if sum.files < 2 {
		return ccFamilyJudged(files)
	}
	for i, k := range ccFamilyMemo {
		if k.sum == sum {
			copy(ccFamilyMemo[1:i+1], ccFamilyMemo[:i])
			ccFamilyMemo[0] = k
			return k.copies, k.branches
		}
	}
	copies, branches = ccFamilyJudged(files)
	if len(ccFamilyMemo) < ccFamilyMemoSize {
		ccFamilyMemo = append(ccFamilyMemo, ccFamilySaid{})
	}
	copy(ccFamilyMemo[1:], ccFamilyMemo)
	ccFamilyMemo[0] = ccFamilySaid{sum, copies, branches}
	return copies, branches
}
