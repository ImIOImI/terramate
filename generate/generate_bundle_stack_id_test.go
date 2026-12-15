// Copyright 2026 Terramate GmbH
// SPDX-License-Identifier: MPL-2.0

package generate_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/madlambda/spells/assert"

	"github.com/terramate-io/terramate/config"
	genreport "github.com/terramate-io/terramate/generate/report"
	"github.com/terramate-io/terramate/project"
	"github.com/terramate-io/terramate/test/sandbox"
)

const stackIDRefComponent = `
define "component" "metadata" {
  class   = "ref"
  name    = "ref"
  version = "1.0.0"
}
define "component" {
  input "ref" {
    type = string
  }
}
generate_hcl "ref.hcl" {
  content {
    ref  = component.input.ref.value
    self = terramate.stack.id
  }
}
`

// stackIDProject is a project whose bundles are instantiated by terramate.tm.hcl.
type stackIDProject struct {
	t *testing.T
	s sandbox.S
}

func newStackIDProject(t *testing.T, files map[string]string) stackIDProject {
	t.Helper()
	p := stackIDProject{t: t, s: sandbox.NoGit(t, true)}
	p.write("components/ref/component.tm.hcl", stackIDRefComponent)
	for name, body := range files {
		p.write(name, body)
	}
	return p
}

func (p stackIDProject) write(name, body string) {
	p.t.Helper()
	path := filepath.Join(p.s.RootDir(), filepath.FromSlash(name))
	assert.NoError(p.t, os.MkdirAll(filepath.Dir(path), 0755))
	assert.NoError(p.t, os.WriteFile(path, []byte(body), 0644))
}

func (p stackIDProject) exists(name string) bool {
	_, err := os.Stat(filepath.Join(p.s.RootDir(), filepath.FromSlash(name)))
	return err == nil
}

// attr returns the value of a quoted attribute in the given file.
func (p stackIDProject) attr(name, attr string) string {
	p.t.Helper()
	data, err := os.ReadFile(filepath.Join(p.s.RootDir(), filepath.FromSlash(name)))
	assert.NoError(p.t, err)
	m := regexp.MustCompile(`(?m)(?:^|[\s{])` + attr + `\s*=\s*"([^"]*)"`).FindSubmatch(data)
	if m == nil {
		p.t.Fatalf("attribute %s not found in %s:\n%s", attr, name, data)
	}
	return string(m[1])
}

// load loads the project from disk, like every new terramate process does.
func (p stackIDProject) load() *config.Root {
	p.t.Helper()
	root, err := config.LoadRoot(p.s.RootDir(), false)
	assert.NoError(p.t, err)
	return root
}

func (p stackIDProject) generate() *genreport.Report {
	p.t.Helper()
	return newGenerateAPIForTest(p.t).Do(p.load(), project.NewPath("/"), 0, project.NewPath("/modules"), nil)
}

func (p stackIDProject) mustGenerate() *genreport.Report {
	p.t.Helper()
	report := p.generate()
	if report.HasFailures() {
		p.t.Fatalf("unexpected failure: %s", report.Full())
	}
	return report
}

// mustBeStable asserts that generating again changes nothing.
func (p stackIDProject) mustBeStable() {
	p.t.Helper()
	report := p.mustGenerate()
	if len(report.Successes) != 0 {
		p.t.Fatalf("expected no changes, got: %s", report.Full())
	}
}

func (p stackIDProject) mustFail(want string) {
	p.t.Helper()
	report := p.generate()
	if !report.HasFailures() {
		p.t.Fatalf("expected failure containing %q, got: %s", want, report.Full())
	}
	if !strings.Contains(report.Full(), want) {
		p.t.Fatalf("expected failure containing %q, got: %s", want, report.Full())
	}
}

// pairBundle defines a bundle with a producer and a consumer that refers to the producer.
func pairBundle(class, body, producerMeta, ref string) string {
	return `
define "bundle" "metadata" {
  class   = "` + class + `"
  name    = "` + class + `"
  version = "1.0.0"
}
define "bundle" {
` + body + `
}
define bundle stack "producer" {
  metadata {
    path = "/stacks/` + class + `/producer"
    ` + producerMeta + `
  }
}
define bundle stack "consumer" {
  metadata {
    path = "/stacks/` + class + `/consumer"
  }
  component "ref" {
    source = "/components/ref"
    inputs {
      ref = ` + ref + `
    }
  }
}
`
}

func instance(name string) string {
	return `
bundle "` + name + `" {
  source = "/bundles/` + name + `"
}
`
}

const (
	pairProducer = "stacks/pair/producer/stack.tm.hcl"
	pairConsumer = "stacks/pair/consumer/component_ref_ref.hcl"
)

func TestBundleStackIDDeclared(t *testing.T) {
	t.Parallel()
	p := newStackIDProject(t, map[string]string{
		"bundles/pair/bundle.tm.hcl": pairBundle("pair", `lets { id = "my-${"producer"}" }`,
			`id = bundle.let.id`, `bundle.stacks.producer.id`),
		"main.tm.hcl": instance("pair"),
	})
	p.mustGenerate()
	assert.EqualStrings(t, "my-producer", p.attr(pairProducer, "id"))
	assert.EqualStrings(t, "my-producer", p.attr(pairConsumer, "ref"))
	p.mustBeStable()

	// The id is a function of the config, so a deleted stack gets the same one.
	assert.NoError(t, os.Remove(filepath.Join(p.s.RootDir(), filepath.FromSlash(pairProducer))))
	p.mustGenerate()
	assert.EqualStrings(t, "my-producer", p.attr(pairProducer, "id"))
}

func TestBundleStackIDMinted(t *testing.T) {
	t.Parallel()
	p := newStackIDProject(t, map[string]string{
		"bundles/pair/bundle.tm.hcl": pairBundle("pair", "", "", `bundle.stacks.producer.id`),
		"main.tm.hcl":                instance("pair"),
	})
	p.mustGenerate()
	id := p.attr(pairProducer, "id")
	assert.IsTrue(t, len(id) == 36, "want a UUID, got %q", id)
	assert.EqualStrings(t, id, p.attr(pairConsumer, "ref"))
	p.mustBeStable()
	assert.EqualStrings(t, id, p.attr(pairProducer, "id"))
}

func TestBundleStackIDExistingStackIsReferenced(t *testing.T) {
	t.Parallel()
	p := newStackIDProject(t, map[string]string{
		"bundles/pair/bundle.tm.hcl": pairBundle("pair", "", "", `bundle.stacks.producer.id`),
		"main.tm.hcl":                instance("pair"),
		pairProducer:                 `stack { id = "on-disk" }`,
	})
	p.mustGenerate()
	assert.EqualStrings(t, "on-disk", p.attr(pairConsumer, "ref"))
}

func TestBundleStackIDSiblingPath(t *testing.T) {
	t.Parallel()
	p := newStackIDProject(t, map[string]string{
		"bundles/pair/bundle.tm.hcl": pairBundle("pair", "", "", `bundle.stacks.producer.path`),
		"main.tm.hcl":                instance("pair"),
	})
	p.mustGenerate()
	assert.EqualStrings(t, "/stacks/pair/producer", p.attr(pairConsumer, "ref"))
}

func TestBundleStackIDFromOtherBundle(t *testing.T) {
	t.Parallel()
	for name, ref := range map[string]string{
		"tm_bundle":  `tm_bundle("a", "a").stacks.producer.id`,
		"tm_bundles": `tm_bundles("a")[0].stacks.producer.id`,
		"export":     `tm_bundle("a", "a").export.id.value`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newStackIDProject(t, map[string]string{
				"bundles/a/bundle.tm.hcl": pairBundle("a", `
  alias = "a"
  export "id" { value = bundle.stacks.producer.id }`, "", `"unused"`),
				"bundles/b/bundle.tm.hcl": pairBundle("b", "", "", ref),
				"main.tm.hcl":             instance("a") + instance("b"),
			})
			p.mustGenerate()
			assert.EqualStrings(t, p.attr("stacks/a/producer/stack.tm.hcl", "id"), p.attr("stacks/b/consumer/component_ref_ref.hcl", "ref"))
			p.mustBeStable()
		})
	}
}

func TestBundleStackIDSkippedStackIsNotListed(t *testing.T) {
	t.Parallel()
	bundle := strings.Replace(pairBundle("pair", "", "", `tm_try(bundle.stacks.producer.id, "absent")`),
		`define bundle stack "producer" {`, "define bundle stack \"producer\" {\n  condition = false", 1)
	p := newStackIDProject(t, map[string]string{
		"bundles/pair/bundle.tm.hcl": bundle,
		"main.tm.hcl":                instance("pair"),
	})
	p.mustGenerate()
	assert.EqualStrings(t, "absent", p.attr(pairConsumer, "ref"))
	assert.IsTrue(t, !p.exists(pairProducer), "skipped stack was created")
}

func TestBundleStackIDInvalid(t *testing.T) {
	t.Parallel()
	p := newStackIDProject(t, map[string]string{
		"bundles/pair/bundle.tm.hcl": pairBundle("pair", "", `id = "no/slashes"`, `"unused"`),
		"main.tm.hcl":                instance("pair"),
	})
	p.mustFail("no/slashes")
}

func TestBundleStackIDStackFileWithoutID(t *testing.T) {
	t.Parallel()

	// A declared id applies to a stack file that has none.
	p := newStackIDProject(t, map[string]string{
		"bundles/pair/bundle.tm.hcl": strings.Replace(
			pairBundle("pair", "", "", `"unused"`),
			`path = "/stacks/pair/consumer"`, "path = \"/stacks/pair/consumer\"\n    id = \"declared\"", 1),
		"main.tm.hcl":                       instance("pair"),
		"stacks/pair/consumer/stack.tm.hcl": `stack {}`,
	})
	p.mustGenerate()
	assert.EqualStrings(t, "declared", p.attr(pairConsumer, "self"))
	p.mustBeStable()

	// Without one there is no id to hand out. It must not be a UUID that nobody persists.
	p = newStackIDProject(t, map[string]string{
		"bundles/pair/bundle.tm.hcl": pairBundle("pair", "", "", `bundle.stacks.producer.id == null ? "null" : "minted"`),
		"main.tm.hcl":                instance("pair"),
		pairProducer:                 `stack {}`,
	})
	p.mustGenerate()
	assert.EqualStrings(t, "null", p.attr(pairConsumer, "ref"))
}

func TestBundleStackIDMismatchWritesNothing(t *testing.T) {
	t.Parallel()
	p := newStackIDProject(t, map[string]string{
		"bundles/pair/bundle.tm.hcl": pairBundle("pair", "", `id = "new"`, `bundle.stacks.producer.id`),
		"main.tm.hcl":                instance("pair"),
		pairProducer:                 `stack { id = "old" }`,
	})
	p.mustFail(`has id "old"`)
	assert.EqualStrings(t, "old", p.attr(pairProducer, "id"))
	assert.IsTrue(t, !p.exists("stacks/pair/consumer"), "generate wrote files despite the mismatch")

	root := p.load()
	outdated, err := newGenerateAPIForTest(t).DetectOutdated(root, root.Tree(), project.NewPath("/modules"))
	assert.NoError(t, err)
	assert.IsTrue(t, strings.Contains(strings.Join(outdated, "\n"), pairProducer), "mismatch not outdated: %v", outdated)
}

func TestBundleStackIDUnstableIDFailsOnSecondRun(t *testing.T) {
	t.Parallel()
	p := newStackIDProject(t, map[string]string{
		"bundles/pair/bundle.tm.hcl": pairBundle("pair", `lets { id = tm_uuid() }`,
			`id = bundle.let.id`, `bundle.stacks.producer.id`),
		"main.tm.hcl": instance("pair"),
	})
	p.mustGenerate()
	id := p.attr(pairProducer, "id")
	p.mustFail(`has id "` + id + `"`)
	assert.EqualStrings(t, id, p.attr(pairProducer, "id"))
}

func TestBundleStackIDDuplicatesWriteNothing(t *testing.T) {
	t.Parallel()

	t.Run("between new stacks", func(t *testing.T) {
		t.Parallel()
		p := newStackIDProject(t, map[string]string{
			"bundles/a/bundle.tm.hcl": pairBundle("a", "", `id = "same"`, `"unused"`),
			"bundles/b/bundle.tm.hcl": pairBundle("b", "", `id = "SAME"`, `"unused"`),
			"main.tm.hcl":             instance("a") + instance("b"),
		})
		p.mustFail("already used by stack")
		assert.IsTrue(t, !p.exists("stacks"), "generate wrote files despite the duplicate")
	})

	t.Run("with an existing stack", func(t *testing.T) {
		t.Parallel()
		p := newStackIDProject(t, map[string]string{
			"bundles/pair/bundle.tm.hcl": pairBundle("pair", "", `id = "same"`, `"unused"`),
			"main.tm.hcl":                instance("pair"),
			"other/stack.tm.hcl":         `stack { id = "same" }`,
		})
		p.mustFail(`already used by stack "/other"`)
		assert.IsTrue(t, !p.exists("stacks"), "generate wrote files despite the duplicate")
	})
}

func TestBundleStackIDSharedStackDir(t *testing.T) {
	t.Parallel()

	shared := func(class, meta string) string {
		return strings.Replace(pairBundle(class, "", meta, `bundle.stacks.producer.id`),
			`"/stacks/`+class+`/producer"`, `"/stacks/shared"`, 1)
	}

	// Two bundles that contribute to one new stack must agree on its id from the first run.
	p := newStackIDProject(t, map[string]string{
		"bundles/a/bundle.tm.hcl": shared("a", ""),
		"bundles/b/bundle.tm.hcl": shared("b", ""),
		"main.tm.hcl":             instance("a") + instance("b"),
	})
	p.mustGenerate()
	id := p.attr("stacks/shared/stack.tm.hcl", "id")
	assert.EqualStrings(t, id, p.attr("stacks/a/consumer/component_ref_ref.hcl", "ref"))
	assert.EqualStrings(t, id, p.attr("stacks/b/consumer/component_ref_ref.hcl", "ref"))

	p = newStackIDProject(t, map[string]string{
		"bundles/a/bundle.tm.hcl": shared("a", `id = "one"`),
		"bundles/b/bundle.tm.hcl": shared("b", `id = "two"`),
		"main.tm.hcl":             instance("a") + instance("b"),
	})
	p.mustFail("different ids")
	assert.IsTrue(t, !p.exists("stacks"), "generate wrote files despite the conflict")
}
