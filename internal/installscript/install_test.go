// Package installscript runs install.sh against a curl and a gh of its own:
// no network, and nothing of the machine's but its shell tools.
package installscript

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// curl serves the files of $FAKE_ROOT/TAG as the release TAG's assets, and
// $FAKE_LATEST as the newest release.
const curl = `#!/bin/sh
out="" format="" fail="" url=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift ;;
    -w) format="$2"; shift ;;
    -f*) fail=1 ;;
    https://*) url="$1" ;;
  esac
  shift
done
case "$url" in
  */releases/latest) printf '%s' "https://github.com/cairophp/cairo/releases/tag/$FAKE_LATEST"; exit 0 ;;
esac
file="$FAKE_ROOT/${url#*/releases/download/}"
if [ ! -f "$file" ]; then
  if [ -n "$format" ]; then printf 404; fi
  if [ -n "$fail" ]; then exit 22; fi
  exit 0
fi
cp "$file" "$out"
if [ -n "$format" ]; then printf 200; fi
`

// gh is signed in when $FAKE_SIGNED_IN is set, names $FAKE_COMMIT as a
// tag's commit, and vouches for a file at the commit $FAKE_ATTESTED alone.
// $FAKE_OLD_GH makes it a gh from before "gh attestation" (command), or
// from before that command's --source-digest (flag).
const gh = `#!/bin/sh
echo "$*" >> "$FAKE_ROOT/gh.log"
case "$1 $2" in
  "auth status") [ -n "$FAKE_SIGNED_IN" ] ;;
  "api repos/cairophp/cairo/commits/tags/"*) printf '%s\n' "$FAKE_COMMIT" ;;
  "attestation verify")
    if [ "$FAKE_OLD_GH" = command ]; then echo 'unknown command "attestation" for "gh"' >&2; exit 1; fi
    if [ "$3" = --help ]; then
      echo "Flags: --bundle --repo --signer-workflow"
      if [ -z "$FAKE_OLD_GH" ]; then echo "       --source-digest"; fi
      exit 0
    fi
    if [ "$FAKE_OLD_GH" = flag ]; then echo "unknown flag: --source-digest" >&2; exit 1; fi
    while [ $# -gt 1 ]; do
      if [ "$1" = --source-digest ]; then [ "$2" = "$FAKE_ATTESTED" ]; exit; fi
      shift
    done
    exit 0 ;; # a check without the commit vouches for every release
  *) exit 1 ;;
esac
`

// fakeTar is the system's tar, with / as $FAKE_ROOT/root: the kit of a glibc release
// is unpacked at /. fakeSudo runs what it is given.
const fakeTar = `#!/bin/sh
for a in "$@"; do
  shift
  if [ "$a" = / ]; then a="$FAKE_ROOT/root"; /usr/bin/mkdir -p "$a"; fi
  set -- "$@" "$a"
done
exec /usr/bin/tar "$@"
`

const fakeSudo = `#!/bin/sh
exec "$@"
`

const commit = "0123456789abcdef0123456789abcdef01234567"

type machine struct {
	t         *testing.T
	root, bin string // the releases, and where the runtime is installed
	path      string // the tools the script finds
	asset     string
	script    string // install.sh, or a copy with a release of the test pinned
}

// newMachine is a machine with the shell tools install.sh uses, the curl
// above, and gh where withGH says so.
func newMachine(t *testing.T, withGH bool) *machine {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("install.sh is for Linux")
	}
	m := &machine{t: t, root: t.TempDir(), bin: t.TempDir(), path: t.TempDir(), script: "../../install.sh"}
	arch := map[string]string{"amd64": "amd64", "arm64": "arm64"}[runtime.GOARCH]
	if arch == "" {
		t.Skipf("no build for %s", runtime.GOARCH)
	}
	m.asset = "cairo-linux-" + arch
	for _, tool := range []string{"bash", "sh", "uname", "mktemp", "rm", "cat", "grep", "install", "sha256sum", "cp", "awk", "cut", "gzip"} {
		real := systemTool(tool)
		if real == "" {
			t.Skipf("the machine has no %s", tool)
		}
		if err := os.Symlink(real, filepath.Join(m.path, tool)); err != nil {
			t.Fatal(err)
		}
	}
	scripts := map[string]string{"curl": curl, "tar": fakeTar, "sudo": fakeSudo}
	if withGH {
		scripts["gh"] = gh
	}
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(m.path, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

// systemTool is the system's own tool of that name, or "": not whatever
// the PATH of the test has first, which can be a wrapper that looks its
// tool up again.
func systemTool(name string) string {
	for _, dir := range []string{"/usr/bin", "/bin", "/usr/local/bin", "/opt/homebrew/bin"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err == nil && !info.IsDir() {
			return filepath.Join(dir, name)
		}
	}
	return ""
}

// release puts a release of the runtime on the machine's GitHub, with its
// SHA256SUMS, and its attestation where attested says so.
func (m *machine) release(tag string, attested bool) {
	m.t.Helper()
	dir := filepath.Join(m.root, tag)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		m.t.Fatal(err)
	}
	bin := []byte("#!/bin/sh\necho cairo " + tag + "\n")
	sum := sha256.Sum256(bin)
	files := map[string][]byte{m.asset: bin, "SHA256SUMS": []byte(hex.EncodeToString(sum[:]) + "  " + m.asset + "\n")}
	if attested {
		files["attestation.sigstore.json"] = []byte("{}")
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			m.t.Fatal(err)
		}
	}
}

// install runs install.sh and returns what it said and whether it ended
// well.
func (m *machine) install(env ...string) (string, bool) {
	m.t.Helper()
	cmd := exec.Command(filepath.Join(m.path, "bash"), m.script)
	cmd.Env = append([]string{"PATH=" + m.path, "HOME=" + m.t.TempDir(), "CAIRO_INSTALL_DIR=" + m.bin, "FAKE_ROOT=" + m.root, "FAKE_COMMIT=" + commit}, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err == nil
}

// pin has the machine run a copy of install.sh in which the release tag, one
// of those from before attestations, has the SHA-256 of the test's SHA256SUMS.
func (m *machine) pin(tag string) {
	m.t.Helper()
	sums, err := os.ReadFile(filepath.Join(m.root, tag, "SHA256SUMS"))
	if err != nil {
		m.t.Fatal(err)
	}
	script, err := os.ReadFile("../../install.sh")
	if err != nil {
		m.t.Fatal(err)
	}
	sum := sha256.Sum256(sums)
	line := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(tag) + ` [0-9a-f]{64}$`)
	if !line.Match(script) {
		m.t.Fatalf("install.sh has no SHA256SUMS of %s", tag)
	}
	m.script = filepath.Join(m.t.TempDir(), "install.sh")
	if err := os.WriteFile(m.script, line.ReplaceAll(script, []byte(tag+" "+hex.EncodeToString(sum[:]))), 0o644); err != nil {
		m.t.Fatal(err)
	}
}

// installed is the release of the runtime on the machine, or "".
func (m *machine) installed() string {
	out, err := exec.Command(filepath.Join(m.bin, "cairo")).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(string(out), "cairo "))
}

func TestAReleaseAndItsAttestation(t *testing.T) {
	for name, c := range map[string]struct {
		tag                  string
		attested, gh, pinned bool
		env                  []string
		installed            bool
		says, saysNot        string
	}{
		"from before attestations":                          {tag: "v0.18.0", pinned: true, installed: true, says: "warning: ASSET is from before attestations: checked by SHA256SUMS alone"},
		"from before attestations, with another SHA256SUMS": {tag: "v0.18.0", says: "SHA256SUMS of v0.18.0 is not the one it was released with; nothing was installed"},
		"a name of before attestations that was no release": {tag: "v0.17.2", says: "has no attestation, and only the releases up to 0.18.0 are without one"},
		"an early name that was no release":                 {tag: "v0.9.3", says: "has no attestation, and only the releases up to 0.18.0 are without one"},
		"a patch after the last without":                    {tag: "v0.18.1", says: "has no attestation, and only the releases up to 0.18.0 are without one"},
		"a release of 1.0":                                  {tag: "v1.0.0", says: "has no attestation, and only the releases up to 0.18.0 are without one"},
		"from before attestations, required":                {tag: "v0.18.0", pinned: true, env: []string{"CAIRO_REQUIRE_ATTESTATION=1"}, says: "CAIRO_REQUIRE_ATTESTATION=1 refuses it"},
		"an attestation that is missing":                    {tag: "v0.19.0", gh: true, env: []string{"FAKE_SIGNED_IN=1"}, says: "has no attestation, and only the releases up to 0.18.0 are without one; nothing was installed"},
		"an attestation that is missing, taken":             {tag: "v0.19.0", env: []string{"CAIRO_REQUIRE_ATTESTATION=0"}, installed: true, says: "warning: ASSET has no attestation"},
		"no gh":                                             {tag: "v0.19.0", attested: true, installed: true, says: "could not be checked (install GitHub's CLI"},
		"no gh, required":                                   {tag: "v0.19.0", attested: true, env: []string{"CAIRO_REQUIRE_ATTESTATION=1"}, says: "CAIRO_REQUIRE_ATTESTATION=1 refuses it"},
		"gh is not signed in":                               {tag: "v0.19.0", attested: true, gh: true, installed: true, says: "gh is not signed in"},
		"a gh from before gh attestation":                   {tag: "v0.19.0", attested: true, gh: true, env: []string{"FAKE_SIGNED_IN=1", "FAKE_ATTESTED=" + commit, "FAKE_OLD_GH=command"}, installed: true, says: "warning: ASSET could not be checked (this gh is too old", saysNot: "not vouched"},
		"a gh from before --source-digest":                  {tag: "v0.19.0", attested: true, gh: true, env: []string{"FAKE_SIGNED_IN=1", "FAKE_ATTESTED=" + commit, "FAKE_OLD_GH=flag"}, installed: true, says: "warning: ASSET could not be checked (this gh is too old", saysNot: "not vouched"},
		"a gh that is too old, required":                    {tag: "v0.19.0", attested: true, gh: true, env: []string{"FAKE_SIGNED_IN=1", "FAKE_ATTESTED=" + commit, "FAKE_OLD_GH=command", "CAIRO_REQUIRE_ATTESTATION=1"}, says: "CAIRO_REQUIRE_ATTESTATION=1 refuses it"},
		"the tag's commit cannot be read":                   {tag: "v0.19.0", attested: true, gh: true, env: []string{"FAKE_SIGNED_IN=1", "FAKE_COMMIT=none"}, installed: true, says: "the commit of v0.19.0 could not be read"},
		"vouched for at the tag's commit":                   {tag: "v0.19.0", attested: true, gh: true, env: []string{"FAKE_SIGNED_IN=1", "FAKE_ATTESTED=" + commit}, installed: true, saysNot: "warning"},
		"an attestation of another release":                 {tag: "v0.19.0", attested: true, gh: true, env: []string{"FAKE_SIGNED_IN=1", "FAKE_ATTESTED=" + strings.Repeat("a", 40)}, says: "is not vouched for by the attestation of v0.19.0; nothing was installed"},
		"an attestation of another release, taken":          {tag: "v0.19.0", attested: true, gh: true, env: []string{"FAKE_SIGNED_IN=1", "FAKE_ATTESTED=" + strings.Repeat("a", 40), "CAIRO_REQUIRE_ATTESTATION=0"}, says: "is not vouched for"},
	} {
		m := newMachine(t, c.gh)
		m.release(c.tag, c.attested)
		if c.pinned {
			m.pin(c.tag)
		}
		out, ok := m.install(append(c.env, "CAIRO_VERSION="+c.tag)...)
		want := ""
		if c.installed {
			want = c.tag
		}
		if got := m.installed(); ok != c.installed || got != want {
			t.Errorf("%s: installed %q (ended well: %v), want %q\n%s", name, got, ok, want, out)
		}
		if says := strings.ReplaceAll(c.says, "ASSET", m.asset); !strings.Contains(out, says) {
			t.Errorf("%s: it does not say %q:\n%s", name, says, out)
		}
		if c.saysNot != "" && strings.Contains(out, c.saysNot) {
			t.Errorf("%s: it says %q:\n%s", name, c.saysNot, out)
		}
	}
}

// With no version named, the newest release is the one GitHub names, and
// every file is that release's.
func TestTheNewestRelease(t *testing.T) {
	m := newMachine(t, false)
	m.release("v0.17.0", false)
	m.release("v0.18.0", false)
	m.pin("v0.18.0")
	if out, ok := m.install("FAKE_LATEST=v0.18.0"); !ok || m.installed() != "v0.18.0" {
		t.Fatalf("installed %q:\n%s", m.installed(), out)
	}
	for _, none := range []string{"", "main", "v0.18.0%2F..", "v0.18.0 x"} {
		m := newMachine(t, false)
		m.release("v0.18.0", false)
		if out, ok := m.install("FAKE_LATEST=" + none); ok || m.installed() != "" || !strings.Contains(out, "is no release of cairophp/cairo") {
			t.Errorf("a newest release named %q: installed %q:\n%s", none, m.installed(), out)
		}
	}
}
