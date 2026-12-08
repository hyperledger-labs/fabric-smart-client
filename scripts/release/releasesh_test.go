/*
Copyright IBM Corp. All Rights Reserved.

SPDX-License-Identifier: Apache-2.0
*/

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The fakes stand in for the tools scripts/release.sh calls. Each appends its arguments
// to $FAKE_LOG.
var fakes = map[string]string{
	// go run ./scripts/release <cmd> and refnode; go mod edit runs the real go; everything
	// else (go test) succeeds.
	"go": `echo "go $*" >> "$FAKE_LOG"
# previous prints the highest final release tag below $1, as TestPreviousCommand checks the
# real command.
previous() {
  p=$( (git tag --list 'v*' | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$'; echo "$1") | sort -u -V | grep -B1 -x -- "$1" | head -n1)
  [[ "$p" != "$1" ]] || { echo "no release before $1" >&2; exit 1; }
  echo "$p"
}
case "$*" in
  "mod edit"*) exec "$REAL_GO" "$@" ;;
  *"scripts/release bump"*) echo v0.29.0 ;;
  # A candidate follows the final release its final release follows.
  *"scripts/release previous"*) v=${!#}; previous "${v%-rc*}" ;;
  # The previous candidate for a candidate after the first, as TestChangelogBase checks.
  *"scripts/release changelog-base"*)
    v=${!#}; n=${v##*-rc}
    if [[ "$v" == *-rc* && "$n" -gt 1 ]]; then echo "${v%-rc*}-rc$((n - 1))"; else previous "${v%-rc*}"; fi ;;
  # The rule is TestCandidateCommand's; here the version is the next candidate unless set.
  *"scripts/release candidate"*) [[ -z "${FAKE_NOT_CANDIDATE:-}" ]] || { echo "release: not the next release candidate" >&2; exit 1; } ;;
  *"refnode version"*) echo '{}' ;;
  *"scripts/release apidiff"*) [[ -z "${FAKE_API_BREAK:-}" ]] || { echo "incompatible API changes" >&2; exit 1; } ;;
  *"scripts/release data"*) echo '{"version":"v0.29.0"}' ;;
  *"scripts/release notes"*) echo "notes ${FAKE_NOTES:-1}" ;;
  # The rule of release-0.29 once v0.29.0 has its data; before, no rule, as committed.
  *"scripts/release mergify"*)
    if [[ -f docs/upgrade/releases/v0.29.0.json ]]; then printf 'pull_request_rules:\n  - label=backport/0.29\n'; else echo 'pull_request_rules: []'; fi ;;
esac`,
	// gh: generate-notes, the release PR lookups, the Tests run and the release.
	"gh": `echo "gh $*" >> "$FAKE_LOG"
case "$*" in
  "auth status -h github.com -a"*) [[ -z "${FAKE_NO_GH:-}" ]] ;;
  "auth status -h github.com"*) [[ -z "${FAKE_NO_GH:-}" && -z "${FAKE_BAD_GH_ACCOUNT:-}" ]] ;;
  "auth status"*) [[ -z "${FAKE_NO_GH:-}" && -z "${FAKE_BAD_GH_ACCOUNT:-}" && -z "${FAKE_BAD_GH_HOST:-}" ]] ;;
  "pr list"*"--search"*) echo "${FAKE_OTHER_RELEASE_PR:-}" ;;
  "pr list"*) echo "${FAKE_OPEN_PR:-}" ;;
  "release view"*) [[ -n "${FAKE_RELEASED:-}" ]] ;;
  "label list"*) echo "${FAKE_LABELS:-}" ;;
  "run list"*"--event push"*) echo "${FAKE_TESTS-success}" ;;
esac`,
	"docker": `[[ -z "${FAKE_NO_DOCKER:-}" ]]`,
	"make":   `echo "make $*" >> "$FAKE_LOG"`,
	// git commit -S: the status line git looks for from a signer. It reads the payload
	// first: git fails the commit if gpg exits before git has written all of it.
	"gpg": `cat >/dev/null; echo "[GNUPG:] SIG_CREATED " >&2; echo signature`,
}

// subGoMod is the go.mod of the fixture's submodule: it requires the root module x at the zero
// version and builds against the checkout, as FSC's submodules do between releases.
const subGoMod = "module x/sub\n\nreplace x => ../\n\nrequire (\n\tx v0.0.0-00010101000000-000000000000 // indirect\n)\n"

// releaseFixture is a repository like FSC's as far as scripts/release.sh can tell, with
// an upgrade guide for v0.29 and tag v0.28.0, cloned from a bare "upstream". v0.28.0 is cut
// with patch releases: its Makefile has the release targets and its Tests run on release-*.
type releaseFixture struct {
	t                  *testing.T
	dir, upstream, log string
	// target is the bare repository the release goes to: upstream, or the fork.
	target string
	env    []string
}

func newReleaseFixture(t *testing.T) *releaseFixture {
	t.Helper()
	files := map[string]string{
		"go.mod":                         "module x\n",
		"sub/go.mod":                     subGoMod,
		"docs/upgrade/v0.28-to-v0.29.md": "guide\n",
		releasesDir + "/README.md":       "readme\n",
		fixturesDir + "/generate.sh":     "#!/usr/bin/env bash\nmkdir -p \"$(dirname \"$0\")/$2\" && echo fixture > \"$(dirname \"$0\")/$2/SHA256SUMS\"\n",
		"scripts/release.sh":             readScript(t, "release.sh"),
		"scripts/tag-release.sh":         readScript(t, "tag-release.sh"),
		"Makefile":                       "release-pr:\n",
		".github/workflows/tests.yml":    "branches: [main, 'release-*']\n",
		".mergify.yml":                   "pull_request_rules: []\n",
	}
	src := newRepo(t, files)
	require.NoError(t, os.Chmod(filepath.Join(src, fixturesDir, "generate.sh"), 0o700))  //nolint:gosec // an executable script
	require.NoError(t, os.Chmod(filepath.Join(src, "scripts", "release.sh"), 0o700))     //nolint:gosec // an executable script
	require.NoError(t, os.Chmod(filepath.Join(src, "scripts", "tag-release.sh"), 0o700)) //nolint:gosec // an executable script
	run(t, src, "add", "-A")
	run(t, src, "commit", "-q", "-m", "executables")
	run(t, src, "tag", "v0.28.0")

	f := &releaseFixture{t: t, upstream: filepath.Join(t.TempDir(), "upstream.git")}
	f.target = f.upstream
	run(t, src, "clone", "-q", "--bare", src, f.upstream)
	f.dir = filepath.Join(t.TempDir(), "fsc")
	run(t, src, "clone", "-q", "-o", "upstream", f.upstream, f.dir)
	for _, c := range [][]string{{"user.email", "test@example.com"}, {"user.name", "test"}, {"tag.gpgsign", "false"}} {
		run(t, f.dir, "config", c[0], c[1])
	}

	realGo, err := exec.LookPath("go")
	require.NoError(t, err)
	bin := t.TempDir()
	for name, body := range fakes {
		require.NoError(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/usr/bin/env bash\n"+body+"\n"), 0o700)) //nolint:gosec // an executable fake
	}
	f.log = filepath.Join(t.TempDir(), "log")
	f.env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_LOG="+f.log,
		"REAL_GO="+realGo,
		"RELEASE_REPO_URL=upstream\\.git$",
		"YES=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
	)
	return f
}

func readScript(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", name))
	require.NoError(t, err)
	return string(b)
}

// asFork makes the checkout release to a fork of upstream, its remote origin, with the
// release tags of upstream as the main repository's. The fork has no release tags.
func (f *releaseFixture) asFork() {
	f.t.Helper()
	f.target = filepath.Join(f.t.TempDir(), "fork.git")
	run(f.t, f.dir, "clone", "-q", "--bare", "--no-tags", f.upstream, f.target)
	run(f.t, f.dir, "remote", "add", "origin", f.target)
	f.env = append(f.env,
		"RELEASE_REPO=someone/fabric-smart-client",
		"RELEASE_REPO_URL=fork\\.git$",
		"RELEASE_MAIN_URL="+f.upstream,
	)
}

// release runs scripts/release.sh step with extra environment variables.
func (f *releaseFixture) release(step string, env ...string) (string, error) {
	cmd := exec.Command(filepath.Join(f.dir, "scripts", "release.sh"), step) //nolint:gosec // a test script
	cmd.Dir = f.dir
	cmd.Env = append(append([]string{}, f.env...), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (f *releaseFixture) mustRelease(step string, env ...string) string {
	f.t.Helper()
	out, err := f.release(step, env...)
	require.NoError(f.t, err, out)
	return out
}

// merge squash-merges the pushed release branch of v0.29.0 into main of the target.
func (f *releaseFixture) merge() { f.mergeTo("v0.29.0", "main") }

// mergeTo squash-merges the pushed release branch of version into branch base of the target,
// as GitHub does.
func (f *releaseFixture) mergeTo(version, base string) {
	f.t.Helper()
	work := filepath.Join(f.t.TempDir(), "merge")
	run(f.t, f.dir, "clone", "-q", "-b", base, f.target, work)
	run(f.t, work, "config", "user.email", "test@example.com")
	run(f.t, work, "config", "user.name", "test")
	run(f.t, work, "merge", "-q", "--squash", "origin/release/"+version)
	run(f.t, work, "commit", "-q", "-m", "build(release): "+version+" (#42)")
	run(f.t, work, "push", "-q", "origin", "HEAD:"+base)
}

// cut prepares, opens, merges and publishes release version from main.
func (f *releaseFixture) cut(version string, env ...string) {
	f.t.Helper()
	f.mustRelease("prepare", append([]string{"VERSION=" + version}, env...)...)
	f.mustRelease("pr")
	f.mergeTo(version, "main")
	run(f.t, f.dir, "switch", "-q", "main")
	f.mustRelease("publish")
}

// majorGuide adds to main of upstream the upgrade guide of v1.0, which its release candidates
// share.
func (f *releaseFixture) majorGuide() {
	f.t.Helper()
	writeFiles(f.t, f.dir, map[string]string{majorGuide: "guide\n"})
	run(f.t, f.dir, "add", "-A")
	run(f.t, f.dir, "commit", "-q", "-m", "docs: v1.0 guide")
	run(f.t, f.dir, "push", "-q", "upstream", "HEAD:main")
}

const majorGuide = "docs/upgrade/v0.28-to-v1.0.md"

// releaseBranch creates release-0.28 on upstream from v0.28.0, with commits of subjects on
// it, as backports add them, oldest first.
func (f *releaseFixture) releaseBranch(subjects ...string) {
	f.t.Helper()
	run(f.t, f.dir, "switch", "-q", "-c", "backport", "v0.28.0")
	for i, s := range subjects {
		writeFiles(f.t, f.dir, map[string]string{fmt.Sprintf("fix%d.txt", i): s + "\n"})
		run(f.t, f.dir, "add", "-A")
		run(f.t, f.dir, "commit", "-q", "-m", s)
	}
	run(f.t, f.dir, "push", "-q", "upstream", "HEAD:refs/heads/release-0.28")
	run(f.t, f.dir, "switch", "-q", "main")
	run(f.t, f.dir, "branch", "-q", "-D", "backport")
}

func (f *releaseFixture) upstreamTags() []string { return f.tagsOf(f.upstream) }

func (f *releaseFixture) tagsOf(repo string) []string {
	f.t.Helper()
	out, err := git(repo, "tag", "--list")
	require.NoError(f.t, err)
	return strings.Fields(out)
}

// branches returns the branches of bare repository repo.
func (f *releaseFixture) branches(repo string) []string {
	f.t.Helper()
	out, err := git(repo, "branch", "--format=%(refname:short)")
	require.NoError(f.t, err)
	return strings.Fields(out)
}

func (f *releaseFixture) logged() string {
	b, _ := os.ReadFile(f.log)
	return string(b)
}

const fixturesDir = "internal/fabric/services/db/driver/sql/testdata"

// targets returns the target_commitish of every generate-notes call in log, in order.
func targets(log string) []string {
	var got []string
	for field := range strings.FieldsSeq(log) {
		if v, ok := strings.CutPrefix(field, "target_commitish="); ok {
			got = append(got, v)
		}
	}
	return got
}

func TestReleaseScript(t *testing.T) {
	t.Parallel()

	t.Run("prepare, pr and publish release the next minor", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)

		out := f.mustRelease("prepare")
		require.Contains(t, out, "make release-pr")
		staged, err := git(f.dir, "diff", "--cached", "--name-only")
		require.NoError(t, err)
		require.ElementsMatch(t, []string{
			releasesDir + "/v0.29.0.json", releasesDir + "/v0.29.0.md", fixturesDir + "/v0.29.0/SHA256SUMS", ".mergify.yml",
			"sub/go.mod",
		}, strings.Fields(staged))
		branch, err := git(f.dir, "branch", "--show-current")
		require.NoError(t, err)
		require.Equal(t, "release/v0.29.0", branch)

		f.mustRelease("pr")
		require.Contains(t, f.logged(), "gh pr create")
		msg, err := git(f.upstream, "log", "-1", "--format=%s%n%b", "release/v0.29.0")
		require.NoError(t, err)
		require.Contains(t, msg, "build(release): v0.29.0")
		require.Contains(t, msg, "Signed-off-by: test <test@example.com>")
		// The submodule requires the release and still builds against the checkout.
		gomod, err := git(f.upstream, "show", "release/v0.29.0:sub/go.mod")
		require.NoError(t, err)
		require.Contains(t, gomod, "x v0.29.0 // indirect")
		require.Contains(t, gomod, "replace x => ../")

		f.merge()
		// The labels follow the released rules: backport/0.29 is created, the label of a
		// minor without a rule is deleted, and a label with a rule stays.
		out = f.mustRelease("publish", "FAKE_LABELS=backport/0.27\nbackport/0.29")
		require.Contains(t, out, `build(release): v0.29.0 (#42)`)
		require.ElementsMatch(t, []string{"v0.28.0", "v0.29.0", "sub/v0.29.0"}, f.upstreamTags())
		require.Contains(t, f.logged(), "gh release create v0.29.0")
		require.Contains(t, f.logged(), "--latest=true")
		require.NotContains(t, f.logged(), "scripts/release apidiff", "a minor may break the API")
		require.Contains(t, f.logged(), "gh label delete backport/0.27")
		require.NotContains(t, f.logged(), "gh label create")

		// Run again with the tags pushed and no GitHub release, publish takes the rules from
		// the tag, and creates the missing label.
		run(t, f.dir, "switch", "-q", "main")
		f.mustRelease("publish")
		require.Contains(t, f.logged(), "gh label create backport/0.29 -R hyperledger-labs/fabric-smart-client")

		// prepare and publish ask GitHub for the changelog of the same base: the commit
		// the release PR is based on, which is the parent of the squash commit.
		base, err := git(f.target, "rev-parse", "main^")
		require.NoError(t, err)
		require.Equal(t, []string{base, base}, targets(f.logged()))

		// Once a newer minor is released, a run for v0.29.0 leaves the labels of the newer one.
		run(t, f.dir, "pull", "-q", "upstream", "main")
		writeFiles(t, f.dir, map[string]string{releasesDir + "/v0.30.0.json": "{}\n"})
		run(t, f.dir, "add", "-A")
		run(t, f.dir, "commit", "-q", "-m", "build(release): v0.30.0 (#43)")
		run(t, f.dir, "push", "-q", "upstream", "HEAD:main")
		require.NoError(t, os.Truncate(f.log, 0))
		out = f.mustRelease("publish", "VERSION=v0.29.0", "FAKE_LABELS=backport/0.30")
		require.Contains(t, out, "a minor newer than v0.29.0 is released; the backport labels stay")
		require.NotContains(t, f.logged(), "gh label")
	})

	// gh auth status without -h and -a fails when any stored host or account does,
	// such as a GitHub Enterprise host or a second github.com account whose token
	// expired; prepare checks only the active github.com account.
	t.Run("prepare ignores failing gh logins it does not use", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)

		out := f.mustRelease("prepare", "FAKE_BAD_GH_HOST=1", "FAKE_BAD_GH_ACCOUNT=1")
		require.Contains(t, out, "make release-pr")
	})

	t.Run("prepare, pr and publish release a patch from its release branch", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.releaseBranch("fix(view): a fix (backport #5)")

		// A patch has no fixtures, so it needs no Docker, and no upgrade guide.
		f.mustRelease("prepare", "VERSION=v0.28.1", "FAKE_NO_DOCKER=1")
		staged, err := git(f.dir, "diff", "--cached", "--name-only")
		require.NoError(t, err)
		require.ElementsMatch(t, []string{releasesDir + "/v0.28.1.json", releasesDir + "/v0.28.1.md", "sub/go.mod"}, strings.Fields(staged))
		gomod, err := os.ReadFile(filepath.Join(f.dir, "sub", "go.mod"))
		require.NoError(t, err)
		require.Contains(t, string(gomod), "x v0.28.1 // indirect")
		parent, err := git(f.dir, "log", "-1", "--format=%s", "HEAD")
		require.NoError(t, err)
		require.Equal(t, "fix(view): a fix (backport #5)", parent, "the release starts from the release branch")
		require.NotContains(t, f.logged(), "make pull-images-database")
		require.Contains(t, f.logged(), "scripts/release apidiff --base v0.28.0 --head upstream/release-0.28")

		f.mustRelease("pr")
		require.Contains(t, f.logged(), "gh pr create -R hyperledger-labs/fabric-smart-client --base release-0.28 --head release/v0.28.1")

		f.mergeTo("v0.28.1", "release-0.28")
		run(t, f.dir, "switch", "-q", "main")
		out := f.mustRelease("publish")
		require.Contains(t, out, `build(release): v0.28.1 (#42)`)
		require.ElementsMatch(t, []string{"v0.28.0", "v0.28.1", "sub/v0.28.1"}, f.upstreamTags())
		tagged, err := git(f.upstream, "rev-parse", "v0.28.1^{commit}")
		require.NoError(t, err)
		head, err := git(f.upstream, "rev-parse", "release-0.28")
		require.NoError(t, err)
		require.Equal(t, head, tagged)
		require.Contains(t, f.logged(), "scripts/release apidiff --base v0.28.0 --head "+tagged)
		require.Contains(t, f.logged(), "previous_tag_name=v0.28.0")
		// A patch is never GitHub's latest release: a newer minor may be out.
		require.Contains(t, f.logged(), "gh release create v0.28.1")
		require.Contains(t, f.logged(), "--latest=false")
		require.NotContains(t, f.logged(), "gh label", "a patch leaves the backport labels")
	})

	t.Run("publish asks which release when two are untagged", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.mustRelease("prepare")
		f.mustRelease("pr")
		f.merge()
		run(t, f.dir, "switch", "-q", "main")
		f.releaseBranch("fix: a fix (backport #5)")
		f.mustRelease("prepare", "VERSION=v0.28.1")
		f.mustRelease("pr")
		f.mergeTo("v0.28.1", "release-0.28")
		run(t, f.dir, "switch", "-q", "main")

		out, err := f.release("publish")
		require.Error(t, err)
		require.Contains(t, out, "more than one untagged release: v0.28.1 v0.29.0; set VERSION")
		f.mustRelease("publish", "VERSION=v0.28.1")
		require.ElementsMatch(t, []string{"v0.28.0", "v0.28.1", "sub/v0.28.1"}, f.upstreamTags())
	})

	t.Run("prepare, pr and publish release a candidate and then the next", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.majorGuide()

		// A candidate has no fixtures, so it needs no Docker, and no backport rules.
		out := f.mustRelease("prepare", "VERSION=v1.0.0-rc1", "FAKE_NO_DOCKER=1")
		require.Contains(t, out, "the upgrade guide of v1.0.0-rc1 is "+majorGuide)
		staged, err := git(f.dir, "diff", "--cached", "--name-only")
		require.NoError(t, err)
		require.ElementsMatch(t, []string{releasesDir + "/v1.0.0-rc1.json", releasesDir + "/v1.0.0-rc1.md", "sub/go.mod"}, strings.Fields(staged))
		// The released modules require each other at the candidate.
		gomod, err := os.ReadFile(filepath.Join(f.dir, "sub", "go.mod"))
		require.NoError(t, err)
		require.Contains(t, string(gomod), "x v1.0.0-rc1")
		require.Contains(t, f.logged(), "scripts/release candidate --version v1.0.0-rc1")
		require.NotContains(t, f.logged(), "scripts/release mergify")
		require.NotContains(t, f.logged(), "make pull-images-database")

		f.mustRelease("pr")
		require.Contains(t, f.logged(), "gh pr create -R hyperledger-labs/fabric-smart-client --base main --head release/v1.0.0-rc1 --title build(release): v1.0.0-rc1")
		f.mergeTo("v1.0.0-rc1", "main")
		run(t, f.dir, "switch", "-q", "main")
		f.mustRelease("publish")
		require.ElementsMatch(t, []string{"v0.28.0", "v1.0.0-rc1", "sub/v1.0.0-rc1"}, f.upstreamTags())
		// A GitHub pre-release, never Latest, which leaves the backport labels and has no Go
		// API to keep.
		require.Contains(t, f.logged(), "gh release create v1.0.0-rc1")
		require.Contains(t, f.logged(), "--latest=false --prerelease")
		require.NotContains(t, f.logged(), "gh label")
		require.NotContains(t, f.logged(), "scripts/release apidiff")
		require.Contains(t, f.logged(), "previous_tag_name=v0.28.0")

		// The next candidate shares the guide, and its changelog starts at the previous one.
		require.NoError(t, os.Truncate(f.log, 0))
		f.cut("v1.0.0-rc2", "FAKE_NO_DOCKER=1")
		require.Contains(t, f.logged(), "previous_tag_name=v1.0.0-rc1")
		require.NotContains(t, f.logged(), "previous_tag_name=v0.28.0")
		require.Contains(t, f.upstreamTags(), "sub/v1.0.0-rc2")
	})

	t.Run("the final release after a candidate is cut as a minor", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.majorGuide()
		f.cut("v1.0.0-rc1")
		require.NoError(t, os.Truncate(f.log, 0))

		out := f.mustRelease("prepare", "VERSION=v1.0.0")
		require.Contains(t, out, "the upgrade guide of v1.0.0 is "+majorGuide)
		staged, err := git(f.dir, "diff", "--cached", "--name-only")
		require.NoError(t, err)
		require.Contains(t, strings.Fields(staged), fixturesDir+"/v1.0.0/SHA256SUMS")
		require.Contains(t, f.logged(), "scripts/release mergify")
		f.mustRelease("pr")
		f.mergeTo("v1.0.0", "main")
		run(t, f.dir, "switch", "-q", "main")
		f.mustRelease("publish")
		require.Contains(t, f.logged(), "gh release create v1.0.0")
		require.Contains(t, f.logged(), "--latest=true")
		require.NotContains(t, f.logged(), "--prerelease")
		// Its changelog lists everything since the last final release.
		require.Contains(t, f.logged(), "previous_tag_name=v0.28.0")
		require.NotContains(t, f.logged(), "previous_tag_name=v1.0.0-rc1")

		// With the tags pushed and no GitHub release, publish picks the final release, which
		// follows its candidates.
		f.mustRelease("publish")
		require.Equal(t, 2, strings.Count(f.logged(), "gh release create v1.0.0 "))
	})

	t.Run("publish asks which release when a candidate and a patch are untagged", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.majorGuide()
		f.mustRelease("prepare", "VERSION=v1.0.0-rc1")
		f.mustRelease("pr")
		f.mergeTo("v1.0.0-rc1", "main")
		run(t, f.dir, "switch", "-q", "main")
		f.releaseBranch("fix: a fix (backport #5)")
		f.mustRelease("prepare", "VERSION=v0.28.1")
		f.mustRelease("pr")
		f.mergeTo("v0.28.1", "release-0.28")
		run(t, f.dir, "switch", "-q", "main")

		out, err := f.release("publish")
		require.Error(t, err)
		require.Contains(t, out, "more than one untagged release: v0.28.1 v1.0.0-rc1; set VERSION")
		f.mustRelease("publish", "VERSION=v1.0.0-rc1")
		require.ElementsMatch(t, []string{"v0.28.0", "v1.0.0-rc1", "sub/v1.0.0-rc1"}, f.upstreamTags())
	})

	t.Run("the release PR of a candidate carries changes to its upgrade guide", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.majorGuide()
		f.mustRelease("prepare", "VERSION=v1.0.0-rc1")
		writeFiles(t, f.dir, map[string]string{majorGuide: "guide, fixed\n"})
		run(t, f.dir, "add", majorGuide)
		f.mustRelease("pr")
		content, err := git(f.dir, "show", "upstream/release/v1.0.0-rc1:"+majorGuide)
		require.NoError(t, err)
		require.Equal(t, "guide, fixed", content)
	})

	t.Run("the cleanup of docs/dev/releasing.md lets prepare run again", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.mustRelease("prepare")
		files := []string{releasesDir + "/v0.29.0.json", releasesDir + "/v0.29.0.md", fixturesDir + "/v0.29.0"}
		run(t, f.dir, append([]string{"rm", "-r", "-f", "-q", "--cached", "--ignore-unmatch"}, files...)...)
		for _, p := range files {
			require.NoError(t, os.RemoveAll(filepath.Join(f.dir, p)))
		}
		run(t, f.dir, "restore", "--staged", "--worktree", ".mergify.yml", "*/go.mod")
		f.mustRelease("prepare")
	})

	t.Run("pr refuses a staged file that is not part of the release", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.mustRelease("prepare")
		writeFiles(t, f.dir, map[string]string{"Makefile": "release-pr:\nother:\n"})
		run(t, f.dir, "add", "Makefile")
		out, err := f.release("pr")
		require.Error(t, err)
		require.Contains(t, out, "not part of the release: Makefile")
	})

	t.Run("the release PR of a minor carries changes to its upgrade guide", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		const guide = "docs/upgrade/v0.28-to-v0.29.md"
		pushed := func() (string, string) {
			t.Helper()
			content, err := git(f.dir, "show", "upstream/release/v0.29.0:"+guide)
			require.NoError(t, err)
			count, err := git(f.dir, "rev-list", "--count", "upstream/main..upstream/release/v0.29.0")
			require.NoError(t, err)
			return content, count
		}
		// A change after prepare goes into the release commit.
		f.mustRelease("prepare")
		writeFiles(t, f.dir, map[string]string{guide: "guide, fixed\n"})
		run(t, f.dir, "add", guide)
		f.mustRelease("pr")
		content, count := pushed()
		require.Equal(t, "guide, fixed", content)
		require.Equal(t, "1", count)

		// A change after the PR is open amends the release commit.
		writeFiles(t, f.dir, map[string]string{guide: "guide, fixed twice\n"})
		run(t, f.dir, "add", guide)
		f.mustRelease("pr")
		content, count = pushed()
		require.Equal(t, "guide, fixed twice", content)
		require.Equal(t, "1", count)

		// On a newer main, prepare refuses to drop the change; the commands it prints
		// carry the change over.
		work := filepath.Join(t.TempDir(), "main")
		run(t, f.dir, "clone", "-q", f.upstream, work)
		run(t, work, "config", "user.email", "test@example.com")
		run(t, work, "config", "user.name", "test")
		writeFiles(t, work, map[string]string{"other.txt": "other\n"})
		run(t, work, "add", "-A")
		run(t, work, "commit", "-q", "-m", "fix: other")
		run(t, work, "push", "-q", "origin", "HEAD:main")
		out, err := f.release("prepare")
		require.Error(t, err)
		require.Contains(t, out, "release/v0.29.0 changes "+guide+", which prepare would drop")
		patch, err := gitRaw(f.dir, "diff", "upstream/main...release/v0.29.0", "--", guide)
		require.NoError(t, err)
		patchFile := filepath.Join(t.TempDir(), "guide.patch")
		require.NoError(t, os.WriteFile(patchFile, patch, 0o600))
		run(t, f.dir, "switch", "-q", "main")
		run(t, f.dir, "branch", "-q", "-D", "release/v0.29.0")
		f.mustRelease("prepare")
		run(t, f.dir, "apply", "--3way", patchFile)
		f.mustRelease("pr")
		content, count = pushed()
		require.Equal(t, "guide, fixed twice", content)
		require.Equal(t, "1", count)
	})

	t.Run("pr updates an open release PR instead of opening another", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.mustRelease("prepare")
		out := f.mustRelease("pr", "FAKE_OPEN_PR=https://example.com/pull/7")
		require.Contains(t, out, "Updated the open release PR https://example.com/pull/7")
		require.NotContains(t, f.logged(), "gh pr create")
	})

	t.Run("publish leaves no tag behind when the push fails", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.mustRelease("prepare")
		f.mustRelease("pr")
		f.merge()
		// The remote refuses every tag.
		hook := filepath.Join(f.upstream, "hooks", "pre-receive")
		require.NoError(t, os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o700)) //nolint:gosec // an executable hook
		out, err := f.release("publish")
		require.Error(t, err)
		require.Contains(t, out, "no tag was created")
		local, err := git(f.dir, "tag", "--list", "*v0.29.0")
		require.NoError(t, err)
		require.Empty(t, local)

		require.NoError(t, os.Remove(hook))
		run(t, f.dir, "switch", "-q", "main")
		f.mustRelease("publish")
		require.ElementsMatch(t, []string{"v0.28.0", "v0.29.0", "sub/v0.29.0"}, f.upstreamTags())
	})

	t.Run("prepare refuses a release without an upgrade guide", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		out, err := f.release("prepare", "VERSION=v0.30.0")
		require.Error(t, err)
		require.Contains(t, out, "no upgrade guide")
	})

	t.Run("prepare refuses a remote that is not the main repository", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		out, err := f.release("prepare", "RELEASE_REPO_URL=github\\.com/hyperledger-labs/fabric-smart-client$")
		require.Error(t, err)
		require.Contains(t, out, "not hyperledger-labs/fabric-smart-client")
	})

	t.Run("a no at the prompt changes nothing", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		cmd := exec.Command(filepath.Join(f.dir, "scripts", "release.sh"), "prepare") //nolint:gosec // a test script
		cmd.Dir = f.dir
		cmd.Env = append(append([]string{}, f.env...), "YES=")
		cmd.Stdin = strings.NewReader("n\n")
		out, err := cmd.CombinedOutput()
		require.Error(t, err)
		require.Contains(t, string(out), "stopped")
		require.Contains(t, string(out), "the upgrade guide of v0.29.0 is docs/upgrade/v0.28-to-v0.29.md")
		branch, err := git(f.dir, "branch", "--show-current")
		require.NoError(t, err)
		require.Equal(t, "main", branch)
	})

	t.Run("publish refuses stale notes and failed tests, then tags nothing", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.mustRelease("prepare")
		f.mustRelease("pr")
		f.merge()

		out, err := f.release("publish", "FAKE_NOTES=2")
		require.Error(t, err)
		require.Contains(t, out, "prepare the release again")

		run(t, f.dir, "switch", "-q", "main")
		out, err = f.release("publish", "FAKE_TESTS=failure")
		require.Error(t, err)
		require.Contains(t, out, "Tests did not pass")
		require.Equal(t, []string{"v0.28.0"}, f.upstreamTags())
	})

	t.Run("a fork releases on its own and links to itself", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.asFork()

		out := f.mustRelease("prepare", "VERSION=v0.29.0")
		require.Contains(t, out, "releasing in the fork someone/fabric-smart-client")
		f.mustRelease("pr")
		require.Contains(t, f.branches(f.target), "release/v0.29.0")
		require.NotContains(t, f.branches(f.upstream), "release/v0.29.0")
		f.merge()
		f.mustRelease("publish")

		require.ElementsMatch(t, []string{"v0.29.0", "sub/v0.29.0"}, f.tagsOf(f.target))
		require.Equal(t, []string{"v0.28.0"}, f.upstreamTags())
		// The fork's tags are not left in the checkout, where a release of the main
		// repository would see them.
		local, err := git(f.dir, "tag", "--list", "*v0.29.0")
		require.NoError(t, err)
		require.Empty(t, local)
		for line := range strings.SplitSeq(strings.TrimSpace(f.logged()), "\n") {
			switch {
			case strings.Contains(line, "generate-notes"):
				// The changelog comes from the main repository, which has the release tags.
				require.Contains(t, line, "repos/hyperledger-labs/fabric-smart-client/releases/generate-notes", line)
			case strings.HasPrefix(line, "gh ") && !strings.HasPrefix(line, "gh auth"):
				require.Contains(t, line, "someone/fabric-smart-client", line)
			}
			if strings.Contains(line, "scripts/release notes") {
				require.Contains(t, line, "--repo someone/fabric-smart-client")
			}
		}
		// The previous release comes from the main repository's tags, and the changelog is
		// generated in the main repository up to the commit the fork's release is based on,
		// which the main repository has.
		require.Contains(t, f.logged(), "previous_tag_name=v0.28.0")
		upstreamMain, err := git(f.upstream, "rev-parse", "main")
		require.NoError(t, err)
		for _, target := range targets(f.logged()) {
			require.Equal(t, upstreamMain, target)
		}
	})

	t.Run("the main repository is released only through its own remote", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.asFork()
		// RELEASE_REPO is the main repository, but REMOTE points to the fork.
		out, err := f.release("prepare", "RELEASE_REPO=hyperledger-labs/fabric-smart-client", "REMOTE=origin",
			"RELEASE_REPO_URL=github\\.com/hyperledger-labs/fabric-smart-client$")
		require.Error(t, err)
		require.Contains(t, out, "not hyperledger-labs/fabric-smart-client")
	})

	t.Run("a dry run writes nothing to GitHub", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.mustRelease("prepare", "DRY_RUN=1")
		out := f.mustRelease("pr", "DRY_RUN=1")
		require.Contains(t, out, "dry run, would run: git push")
		require.Contains(t, out, "dry run, would run: gh pr create")
		out = f.mustRelease("publish", "DRY_RUN=1")
		require.Contains(t, out, "checking release/v0.29.0 as if it were merged")
		// A dry release-pr committed nothing, so there is no release commit to list tags of.
		require.Contains(t, out, "tagging needs the release commit")
		require.Contains(t, out, "dry run, would run: ./scripts/tag-release.sh --push=upstream v0.29.0")
		require.Contains(t, out, "dry run, would run: gh release create v0.29.0")

		// Nothing was committed, pushed or tagged, and gh only read.
		subject, err := git(f.dir, "log", "-1", "--format=%s")
		require.NoError(t, err)
		require.Equal(t, "executables", subject)
		require.Equal(t, []string{"main"}, f.branches(f.upstream))
		require.Equal(t, []string{"v0.28.0"}, f.upstreamTags())
		for _, w := range []string{"gh pr create", "gh release create"} {
			require.NotContains(t, f.logged(), w)
		}
	})

	t.Run("the make targets pass the settings on", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		writeFiles(t, f.dir, map[string]string{"Makefile": makeTargets(t)})
		run(t, f.dir, "add", "Makefile")
		run(t, f.dir, "commit", "-q", "-m", "make")
		run(t, f.dir, "push", "-q", "upstream", "HEAD:main")
		// The make fake on the fixture's PATH would swallow the call; run the real make.
		mk, err := exec.LookPath("make")
		require.NoError(t, err)
		cmd := exec.Command(mk, "release-prepare", "DRY_RUN=1", "VERSION=v0.29.0") //nolint:gosec // a test
		cmd.Dir = f.dir
		cmd.Env = f.env
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		require.Contains(t, string(out), "dry run: nothing is written to GitHub")
		require.NotContains(t, f.logged(), "scripts/release bump", "VERSION reached the script")
	})

	t.Run("a release opened again after the merge is published from its second commit", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.mustRelease("prepare")
		f.mustRelease("pr")
		f.merge()
		first, err := git(f.upstream, "rev-parse", "main")
		require.NoError(t, err)

		// The release is opened again: a second release PR updates the files on main.
		run(t, f.dir, "switch", "-q", "main")
		f.mustRelease("prepare", "FAKE_NOTES=2")
		f.mustRelease("pr")
		work := filepath.Join(t.TempDir(), "merge2")
		run(t, f.dir, "clone", "-q", f.upstream, work)
		run(t, work, "config", "user.email", "test@example.com")
		run(t, work, "config", "user.name", "test")
		writeFiles(t, work, map[string]string{releasesDir + "/v0.29.0.md": "notes 2\n"})
		run(t, work, "commit", "-q", "-am", "build(release): v0.29.0 (#43)")
		run(t, work, "push", "-q", "origin", "HEAD:main")
		second, err := git(f.upstream, "rev-parse", "main")
		require.NoError(t, err)
		require.NotEqual(t, first, second)

		run(t, f.dir, "switch", "-q", "main")
		out := f.mustRelease("publish", "FAKE_NOTES=2")
		require.Contains(t, out, `build(release): v0.29.0 (#43)`)
		tagged, err := git(f.upstream, "rev-list", "-n1", "v0.29.0")
		require.NoError(t, err)
		require.Equal(t, second, tagged)
	})

	t.Run("a tag that was never pushed does not count as released", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.mustRelease("prepare")
		f.mustRelease("pr")
		f.merge()
		run(t, f.dir, "switch", "-q", "main")
		run(t, f.dir, "fetch", "-q", "upstream", "main")
		run(t, f.dir, "tag", "v0.29.0", "upstream/main") // local only, never pushed
		out, err := f.release("publish")
		// The script sees the release as untagged and goes on, until tag-release.sh refuses
		// the local tag that exists: the maintainer removes it, nothing reached the remote.
		require.Error(t, err)
		require.Contains(t, out, "release v0.29.0 is")
		require.Contains(t, out, "already exist")
		require.Equal(t, []string{"v0.28.0"}, f.upstreamTags())
	})

	t.Run("publish creates a missing GitHub release after the tags were pushed", func(t *testing.T) {
		t.Parallel()
		f := newReleaseFixture(t)
		f.mustRelease("prepare")
		f.mustRelease("pr")
		f.merge()
		// A publish that pushed the tags and stopped before the GitHub release.
		run(t, f.dir, "fetch", "-q", "upstream", "main")
		run(t, f.dir, "push", "-q", "upstream", "upstream/main:refs/tags/v0.29.0")

		out := f.mustRelease("publish")
		require.Contains(t, out, "has no GitHub release")
		require.Contains(t, f.logged(), "gh release create v0.29.0")
	})
}

// TestReleaseScriptRefuses triggers every check of scripts/release.sh that stops a step, and
// checks that the step said why and left the remote as it was.
func TestReleaseScriptRefuses(t *testing.T) {
	t.Parallel()
	// Each case sets up a fixture, then runs step with env and expects the error want.
	merged := func(f *releaseFixture) {
		f.mustRelease("prepare")
		f.mustRelease("pr")
		f.merge()
	}
	for _, tc := range []struct {
		name    string
		setup   func(f *releaseFixture)
		step    string
		env     []string
		want    string
		wantNot string
	}{
		{name: "prepare without the remote", step: "prepare", env: []string{"REMOTE=nowhere"}, want: "no remote nowhere"},
		{name: "prepare on a dirty tree", setup: func(f *releaseFixture) {
			writeFiles(f.t, f.dir, map[string]string{"go.mod": "module y\n"})
		}, step: "prepare", want: "the working tree is not clean"},
		{name: "prepare without gh", step: "prepare", env: []string{"FAKE_NO_GH=1"}, want: "gh is not logged in to github.com"},
		{name: "prepare without Docker", step: "prepare", env: []string{"FAKE_NO_DOCKER=1"}, want: "Docker is not running"},
		{name: "prepare an invalid version", step: "prepare", env: []string{"VERSION=v0.29"}, want: "a release is vX.Y.Z"},
		{name: "prepare a patch without its release branch", step: "prepare", env: []string{"VERSION=v0.28.1"}, want: "upstream has no branch release-0.28"},
		{name: "prepare a patch with a feature", setup: func(f *releaseFixture) {
			f.releaseBranch("feat(view): a feature (backport #5)")
		}, step: "prepare", env: []string{"VERSION=v0.28.1"}, want: "a patch carries fixes only"},
		{name: "prepare a patch with a breaking change", setup: func(f *releaseFixture) {
			f.releaseBranch("fix(view)!: a breaking fix (backport #5)")
		}, step: "prepare", env: []string{"VERSION=v0.28.1"}, want: "a patch carries fixes only"},
		{name: "prepare a patch with a breaking change footer", setup: func(f *releaseFixture) {
			// The footer is far below its header, and a later fix is clean: only the
			// breaking commit is named.
			f.releaseBranch("fix(view): a breaking fix (backport #5)\n\n"+strings.Repeat("line\n", 120)+"BREAKING CHANGE: it breaks",
				"fix(view): a clean fix (backport #6)")
		}, step: "prepare", env: []string{"VERSION=v0.28.1"}, want: "fix(view): a breaking fix (backport #5)", wantNot: "a clean fix"},
		{name: "prepare a patch that breaks the Go API", setup: func(f *releaseFixture) {
			f.releaseBranch("fix(view): a fix (backport #5)")
		}, step: "prepare", env: []string{"VERSION=v0.28.1", "FAKE_API_BREAK=1"}, want: "incompatible API changes"},
		{name: "publish a patch that breaks the Go API", setup: func(f *releaseFixture) {
			f.releaseBranch("fix(view): a fix (backport #5)")
			f.mustRelease("prepare", "VERSION=v0.28.1")
			f.mustRelease("pr")
			f.mergeTo("v0.28.1", "release-0.28")
			run(f.t, f.dir, "switch", "-q", "main")
		}, step: "publish", env: []string{"FAKE_API_BREAK=1"}, want: "incompatible API changes"},
		{name: "prepare a patch of a minor cut before patch releases", setup: func(f *releaseFixture) {
			// A minor whose Makefile has no release targets, as v0.28.0 of FSC.
			run(f.t, f.dir, "switch", "-q", "-c", "old", "v0.28.0")
			run(f.t, f.dir, "rm", "-q", "Makefile")
			run(f.t, f.dir, "commit", "-q", "-m", "fix: a fix (backport #5)")
			run(f.t, f.dir, "push", "-q", "upstream", "HEAD:refs/heads/release-0.28")
			run(f.t, f.dir, "switch", "-q", "main")
		}, step: "prepare", env: []string{"VERSION=v0.28.1"}, want: "release-0.28 predates patch releases"},
		{name: "prepare while another release PR is open", step: "prepare", env: []string{"FAKE_OTHER_RELEASE_PR=release/v0.30.0"}, want: "release PR release/v0.30.0 is open"},
		{name: "prepare a tagged release", step: "prepare", env: []string{"VERSION=v0.28.0"}, want: "v0.28.0 is tagged already"},
		{name: "prepare a version the candidate check refuses", step: "prepare", env: []string{"VERSION=v1.0.0-rc2", "FAKE_NOT_CANDIDATE=1"}, want: "not the next release candidate"},
		{name: "prepare a tagged candidate", setup: func(f *releaseFixture) {
			run(f.t, f.dir, "tag", "v1.0.0-rc1")
			run(f.t, f.dir, "push", "-q", "upstream", "v1.0.0-rc1")
		}, step: "prepare", env: []string{"VERSION=v1.0.0-rc1"}, want: "v1.0.0-rc1 is tagged already"},
		{name: "prepare with no release before", setup: func(f *releaseFixture) {
			writeFiles(f.t, f.dir, map[string]string{"docs/upgrade/v0.0-to-v0.1.md": "guide\n"})
			run(f.t, f.dir, "add", "-A")
			run(f.t, f.dir, "commit", "-q", "-m", "guide")
			run(f.t, f.dir, "push", "-q", "upstream", "HEAD:main")
		}, step: "prepare", env: []string{"VERSION=v0.1.0"}, want: "no release before v0.1.0"},
		{name: "pr off a release branch", step: "pr", want: "check out release/vX.Y.Z or release/vX.0.0-rcN first"},
		{name: "pr with unstaged changes", setup: func(f *releaseFixture) {
			f.mustRelease("prepare")
			writeFiles(f.t, f.dir, map[string]string{"go.mod": "module y\n"})
		}, step: "pr", want: "changes that are not staged"},
		{name: "pr with nothing staged", setup: func(f *releaseFixture) {
			run(f.t, f.dir, "switch", "-q", "-c", "release/v0.29.0")
		}, step: "pr", want: "nothing staged"},
		{name: "publish on a dirty tree", setup: func(f *releaseFixture) {
			writeFiles(f.t, f.dir, map[string]string{"go.mod": "module y\n"})
		}, step: "publish", want: "the working tree is not clean"},
		{name: "publish with nothing merged", step: "publish", want: "no release of hyperledger-labs/fabric-smart-client on upstream"},
		{name: "publish in a fork that has the main repository's releases on main", setup: func(f *releaseFixture) {
			// The fork's main has the data file of v0.28.0, which is tagged only in the main
			// repository, and the main repository's tags are fetched locally.
			writeFiles(f.t, f.dir, map[string]string{releasesDir + "/v0.28.0.json": "{}\n", releasesDir + "/v0.28.0.md": "notes\n"})
			run(f.t, f.dir, "add", "-A")
			run(f.t, f.dir, "commit", "-q", "-m", "build(release): v0.28.0 (#1)")
			run(f.t, f.dir, "push", "-q", "upstream", "HEAD:main")
			f.asFork()
			run(f.t, f.dir, "push", "-q", "origin", "HEAD:main")
		}, step: "publish", env: []string{"FAKE_RELEASED="}, want: "no release of someone/fabric-smart-client on origin"},
		{name: "publish when every release is out", setup: func(f *releaseFixture) {
			merged(f)
			run(f.t, f.dir, "switch", "-q", "main")
			f.mustRelease("publish")
		}, step: "publish", env: []string{"FAKE_RELEASED=1"}, want: "no untagged release on upstream"},
		{name: "publish a data file a release PR did not add", setup: func(f *releaseFixture) {
			writeFiles(f.t, f.dir, map[string]string{releasesDir + "/v0.29.0.json": "{}\n"})
			run(f.t, f.dir, "add", "-A")
			run(f.t, f.dir, "commit", "-q", "-m", "docs: add a file")
			run(f.t, f.dir, "push", "-q", "upstream", "HEAD:main")
		}, step: "publish", want: "not a release PR"},
		{name: "publish with two untagged releases", setup: func(f *releaseFixture) {
			writeFiles(f.t, f.dir, map[string]string{releasesDir + "/v0.29.0.json": "{}\n", releasesDir + "/v0.30.0.json": "{}\n"})
			run(f.t, f.dir, "add", "-A")
			run(f.t, f.dir, "commit", "-q", "-m", "build(release): two")
			run(f.t, f.dir, "push", "-q", "upstream", "HEAD:main")
		}, step: "publish", want: "more than one untagged release"},
		{
			name: "publish a version that is not untagged", setup: merged, step: "publish", env: []string{"VERSION=v0.30.0"},
			want: "no release v0.30.0 on upstream",
		},
		{name: "publish before Tests ran on the release commit", setup: func(f *releaseFixture) {
			merged(f)
			run(f.t, f.dir, "switch", "-q", "main")
		}, step: "publish", env: []string{"FAKE_TESTS="}, want: "Tests did not pass on the release commit"},
		{name: "dry-run publish with nothing prepared", setup: func(f *releaseFixture) {
			run(f.t, f.dir, "switch", "-q", "-c", "release/v0.29.0")
		}, step: "publish", env: []string{"DRY_RUN=1"}, want: "nothing staged or committed"},
		{name: "dry-run publish with stale notes", setup: func(f *releaseFixture) {
			f.mustRelease("prepare")
		}, step: "publish", env: []string{"DRY_RUN=1", "FAKE_NOTES=2"}, want: "prepare the release again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newReleaseFixture(t)
			if tc.setup != nil {
				tc.setup(f)
			}
			branches, tags, logged := f.branches(f.upstream), f.upstreamTags(), f.logged()
			out, err := f.release(tc.step, tc.env...)
			require.Error(t, err, out)
			require.Contains(t, out, tc.want)
			if tc.wantNot != "" {
				require.NotContains(t, out, tc.wantNot)
			}
			// The refused step wrote nothing: no tag or branch on the remote, no PR or release.
			require.Equal(t, tags, f.upstreamTags())
			require.Equal(t, branches, f.branches(f.upstream))
			added := strings.TrimPrefix(f.logged(), logged)
			require.NotContains(t, added, "gh pr create")
			require.NotContains(t, added, "gh release create")
		})
	}
}

// makeTargets returns the release targets of the repository's Makefile.
func makeTargets(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "Makefile"))
	require.NoError(t, err)
	var targets []string
	keep := false
	for line := range strings.Lines(string(b)) {
		if strings.HasPrefix(line, ".PHONY: release-prepare") {
			keep = true
		}
		if keep && strings.TrimSpace(line) == "" {
			break
		}
		if keep {
			targets = append(targets, line)
		}
	}
	require.NotEmpty(t, targets)
	return strings.Join(targets, "")
}

// TestFakeGPGReadsPayload signs a commit through the fake gpg with a message larger than a
// pipe buffer: a fake that exits before reading the payload makes git fail writing it. The
// commit carries the fake's signature, so the fake signed it, not a signer from git config.
func TestFakeGPGReadsPayload(t *testing.T) {
	t.Parallel()
	f := newReleaseFixture(t)
	cmd := exec.Command("git", "commit", "-q", "-S", "--allow-empty", "-F", "-")
	cmd.Dir = f.dir
	cmd.Env = f.env
	cmd.Stdin = strings.NewReader(strings.Repeat("x", 1<<20))
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	commit, err := exec.Command("git", "-C", f.dir, "cat-file", "commit", "HEAD").Output()
	require.NoError(t, err)
	require.Contains(t, string(commit), "\ngpgsig signature\n", "signed by the fake gpg")
}
