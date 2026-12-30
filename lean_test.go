package main

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
)

const desktopTags = "production,mygo_nowebview,mygo_noinspector"

func TestEveryBuildIsLean(t *testing.T) {
	b, err := os.ReadFile("Makefile")
	if err != nil {
		t.Fatal(err)
	}
	mk := string(b)
	vars := make(map[string]string)
	for _, m := range regexp.MustCompile(`(?m)^(\w+)\s*:?=\s*(.*)$`).FindAllStringSubmatch(mk, -1) {
		vars["$("+m[1]+")"] = m[2]
	}
	ref := regexp.MustCompile(`\$\(\w+\)`)
	tags := regexp.MustCompile(`-tags[ =]("[^"]+"|[^ ]+)`)
	// A line that builds or installs package main (" ." at its end, or
	// before "||" or "&&"); the launcher and go run lines build others.
	main := regexp.MustCompile(`go (build|install) .* \.( |$|;)`)
	builds := make(map[string]bool)
	var target string
	for _, l := range strings.Split(mk, "\n") {
		if name, _, ok := strings.Cut(l, ":"); ok && !strings.ContainsAny(name, " \t") {
			target = name
		}
		if !main.MatchString(l) {
			continue
		}
		builds[target] = true
		m := tags.FindStringSubmatch(ref.ReplaceAllStringFunc(l, func(k string) string { return vars[k] }))
		if m == nil {
			t.Errorf("%s has no build tags: %s", target, l)
			continue
		}
		got := strings.Fields(strings.ReplaceAll(strings.Trim(m[1], "\""), ",", " "))
		want := strings.Split(desktopTags, ",")
		if target == "dev-once" {
			want[0] = "dev"
		} else if target == "cli" || target == "release-cli" {
			want = []string{"nogui"}
		} else if strings.HasPrefix(target, "release-") || target == "build-release" {
			want = append(want, "packedassets")
		}
		for _, tag := range want {
			if !slices.Contains(got, tag) {
				t.Errorf("%s lacks %s in %v", target, tag, got)
			}
		}
	}
	for _, name := range []string{"build", "dev-once", "cli", "build-release", "release-cli", "release-windows", "release-linux"} {
		if !builds[name] {
			t.Errorf("missing build of MegaPie in %s", name)
		}
	}
	if !regexp.MustCompile(`(?m)^install:[ \t]+build[ \t]*$`).MatchString(mk) {
		t.Error("install must use the checked build target")
	}
	d, err := os.ReadFile("Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`go build -tags nogui\b`).Match(d) {
		t.Error("the Dockerfile's build must be headless")
	}
}

func TestReleaseDependencies(t *testing.T) {
	for _, c := range []struct{ goos, tags string }{
		// packedassets and comlauncher embed files a release makes first,
		// and do not select the GUI toolkit.
		{"linux", "nogui"},
		{"linux", desktopTags},
		{"windows", desktopTags},
		{"darwin", desktopTags},
	} {
		cmd := exec.Command("go", "list", "-deps", "-tags", c.tags, ".")
		// go list runs no compiler, so the darwin app's cgo files are
		// listed on any system; GOPROXY off keeps it off the network.
		cgo := "0"
		if c.goos != "windows" && c.tags != "nogui" {
			cgo = "1"
		}
		cmd.Env = append(os.Environ(), "GOOS="+c.goos, "GOARCH=amd64", "CGO_ENABLED="+cgo, "GOPROXY=off", "GOFLAGS=-mod=readonly")
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			skipOffline(t, stderr.String())
			t.Fatalf("go list %s %s: %v\n%s", c.goos, c.tags, err, stderr.String())
		}
		deps := "\n" + string(out)
		for _, retired := range []string{"github.com/wailsapp/", "git.sr.ht/~jackmordaunt/go-toast/", "github.com/atotto/clipboard", "github.com/asaskevich/govalidator", "golang.org/x/net/trace"} {
			if strings.Contains(deps, "\n"+retired) {
				t.Errorf("%s with -tags %s links %s", c.goos, c.tags, retired)
			}
		}
		if got := strings.Contains(deps, "\ngithub.com/egoist/mygo/"); got != (c.tags != "nogui") {
			t.Errorf("%s with -tags %s links MyGo: %t", c.goos, c.tags, got)
		}
	}
}

// The linker drops a method nothing calls unless a reachable function
// calls reflect's Method, or MethodByName with a name it can't know: then
// it keeps every exported method of every reachable type. One such call
// cost magpie about 7MB (shittosurunano on X): html/template's, through
// gRPC's tracing, and Go 1.26's reflect.Value.Methods,
// kept by protobuf's MethodByName("Methods") before v1.36.12.
func TestNothingKeepsEveryMethod(t *testing.T) {
	if testing.Short() {
		t.Skip("links the whole binary")
	}
	t.Run("cli-windows", func(t *testing.T) {
		t.Parallel()
		noReflectMethod(t, "windows", "nogui")
	})
	t.Run("app-windows", func(t *testing.T) {
		t.Parallel()
		noReflectMethod(t, "windows", desktopTags)
	})
	if runtime.GOOS == "darwin" {
		t.Run("app-darwin", func(t *testing.T) {
			t.Parallel()
			noReflectMethod(t, "darwin", desktopTags)
		})
	}
}

func noReflectMethod(t *testing.T, goos, tags string) {
	args := []string{"build", "-tags", tags, "-ldflags=-dumpdep", "-o", filepath.Join(t.TempDir(), "magpie.bin")}
	cmd := exec.Command("go", append(args, ".")...)
	// The Mac app links AppKit through cgo, so it is built for this Mac.
	arch, cgo := "amd64", "0"
	if goos == "darwin" {
		arch, cgo = runtime.GOARCH, "1"
	}
	cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+arch, "CGO_ENABLED="+cgo, "GOPROXY=off", "GOWORK=off", "GOFLAGS=-mod=readonly")
	dump, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// -dumpdep writes "from -> to" for every edge the linker marks, a
	// symbol that calls reflect so flagged <ReflectMethod>.
	seen := map[string]bool{}
	var other []string
	sc := bufio.NewScanner(dump)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		l := sc.Text()
		from, _, ok := strings.Cut(l, " -> ")
		if !ok {
			if len(other) < 20 {
				other = append(other, l)
			}
			continue
		}
		if name, ok := strings.CutSuffix(from, " <ReflectMethod>"); ok {
			seen[name] = true
		}
	}
	if err := cmd.Wait(); err != nil {
		skipOffline(t, strings.Join(other, "\n"))
		t.Fatalf("go build: %v\n%s", err, strings.Join(other, "\n"))
	}
	var names []string
	for n := range seen {
		names = append(names, n)
	}
	sort.Strings(names)
	if len(names) > 0 {
		t.Errorf("reachable calls of reflect's Method or MethodByName keep every exported method (find who reaches each with go build -ldflags=-dumpdep):\n%s", strings.Join(names, "\n"))
	}
}

// These build for other systems with GOPROXY off, so a module only another
// system needs may be missing from this machine's cache. CI runs go mod
// download first (test.yml), which fetches every module go.mod lists.
func skipOffline(t *testing.T, out string) {
	t.Helper()
	if strings.Contains(out, "GOPROXY=off") || strings.Contains(out, "module lookup disabled") {
		t.Skipf("a module isn't in the cache (go mod download fetches it):\n%s", out)
	}
}
