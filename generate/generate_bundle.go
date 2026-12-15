// Copyright 2026 Terramate GmbH
// SPDX-License-Identifier: MPL-2.0

package generate

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"github.com/terramate-io/terramate/config"
	"github.com/terramate-io/terramate/errors"
	genreport "github.com/terramate-io/terramate/generate/report"
	"github.com/terramate-io/terramate/hcl"
	"github.com/terramate-io/terramate/project"
	"github.com/terramate-io/terramate/stack"
)

func (g *gState) generateBundleStacks(report *genreport.Report, allowCreate bool) {
	// Without allowCreate nothing is written. In this case the remaining setup is still
	// required to find out which other files are outdated.
	if !g.checkBundleStackIDs(report) && allowCreate {
		return
	}

	// Creating a stack reloads its subtree, which replaces the tree nodes of all stacks nested
	// below it. Therefore all stacks are created first, before anything is attached to their nodes.
	createdBy := map[project.Path]*config.Bundle{}
	for _, bundle := range g.registry.Bundles {
		for _, stack := range bundle.Stacks {
			if g.createBundleStack(bundle, stack, report, allowCreate) {
				createdBy[stack.Dir] = bundle
			}
		}
	}

	for _, bundle := range g.registry.Bundles {
		for _, stack := range bundle.Stacks {
			g.setupBundleStack(bundle, stack, createdBy[stack.Dir] == bundle)
		}
	}
}

// checkBundleStackIDs reports a failure for each bundle stack whose ID can't be used.
// It runs before any stack is created, so that nothing is written in this case.
func (g *gState) checkBundleStackIDs(report *genreport.Report) bool {
	valid := true
	fail := func(dir project.Path, format string, args ...any) {
		report.AddFailure(dir, errors.E(config.ErrStackValidation, fmt.Sprintf(format, args...)))
		valid = false
	}

	// IDs are compared like in config.LoadAllStacks.
	dirByID := map[string]project.Path{}
	for _, tree := range g.root.Tree().Stacks() {
		if id := tree.Node.Stack.ID; id != "" {
			dirByID[strings.ToLower(id)] = tree.Dir()
		}
	}

	newIDs := map[project.Path]string{}
	for _, bundle := range g.registry.Bundles {
		for _, st := range bundle.Stacks {
			if st.Skipped || st.ID == "" {
				continue
			}

			tree, ok := g.root.Lookup(st.Dir)
			exists := ok && tree.IsStack()
			if exists && tree.Node.Stack.ID != "" {
				if id := tree.Node.Stack.ID; st.DeclaredID != "" && st.DeclaredID != id {
					fail(st.Dir, "stack has id %q but bundle %q declares %q: the id of an existing stack is never changed, "+
						"because state may be stored under it. Declare an id that is the same on every run, or edit the stack",
						id, bundle.Name, st.DeclaredID)
				}
				continue
			}

			if id, ok := newIDs[st.Dir]; ok {
				if id != st.ID {
					fail(st.Dir, "bundles define different ids for the same stack: %q and %q", id, st.ID)
				}
				continue
			}
			newIDs[st.Dir] = st.ID

			if dir, ok := dirByID[strings.ToLower(st.ID)]; ok {
				fail(st.Dir, "id %q of bundle %q is already used by stack %q", st.ID, bundle.Name, dir)
				continue
			}
			dirByID[strings.ToLower(st.ID)] = st.Dir
		}
	}
	return valid
}

// createBundleStack creates the stack if it doesn't exist yet and reports if it was created.
func (g *gState) createBundleStack(bundle *config.Bundle, stackMeta config.StackMetadata, report *genreport.Report, allowCreate bool) bool {
	logger := log.With().
		Str("action", "generate.createBundleStack()").
		Str("bundle", bundle.Name).
		Str("stack", stackMeta.Name).
		Logger()

	if stackMeta.Skipped {
		logger.Debug().Msg("skipping stack because of condition attribute")
		return false
	}

	stackTree, ok := g.root.Lookup(stackMeta.Dir)
	if ok && stackTree.IsStack() {
		logger.Debug().Msg("stack already exists: skipping")
		return false
	}

	if !allowCreate {
		report.AddFailure(stackMeta.Dir, errors.E("stack not generated"))
		return false
	}

	id := stackMeta.ID
	if id == "" {
		id = uuid.NewString()
	}

	// We only write ID. Other attributes will be inherited dynamically from the bundle stack.
	stackCfg := config.Stack{
		Dir: stackMeta.Dir,
		ID:  id,
	}

	logger.Debug().Msg("creating stack")

	err := stack.Create(g.root, stackCfg)
	if err != nil {
		report.AddFailure(stackMeta.Dir, err)
		return false
	}

	logger.Debug().Msg("loading stack")

	err = g.root.LoadSubTree(stackMeta.Dir)
	if err != nil {
		report.AddFailure(stackMeta.Dir, err)
		return false
	}

	logger.Debug().Msg("stack loaded successfully")

	if _, ok := g.root.Lookup(stackMeta.Dir); !ok {
		panic(errors.E(errors.ErrInternal, "just created stack %s cannot be loaded", stackMeta.Dir))
	}

	logger.Debug().Msg("adding created file to report")

	dirReport := genreport.Dir{}
	dirReport.AddCreatedFile(stack.DefaultFilename)
	report.AddDirReport(stackMeta.Dir, dirReport)
	return true
}

// setupBundleStack attaches the bundle's runtime components to the stack.
// If the stack was just created by this bundle, its metadata is set as well.
func (g *gState) setupBundleStack(bundle *config.Bundle, stackMeta config.StackMetadata, created bool) {
	if stackMeta.Skipped {
		return
	}

	stackTree, ok := g.root.Lookup(stackMeta.Dir)
	if !ok || !stackTree.IsStack() {
		// The stack doesn't exist because creating it failed or wasn't allowed.
		return
	}

	st := stackTree.Node.Stack
	if st.ID == "" {
		st.ID = stackMeta.DeclaredID
	}

	if created {
		st.Name = stackMeta.Name
		st.Description = stackMeta.Description
		st.Tags = stackMeta.Tags
		st.After = stackMeta.After
		st.Before = stackMeta.Before
		st.Wants = stackMeta.Wants
		st.WantedBy = stackMeta.WantedBy
		st.Watch = stackMeta.Watch
	}

	// attaching its runtime components
	stackTree.Node.Components = mergeComponentList(stackTree.Node.Components, stackMeta.Components, bundle.Source)
}

func mergeComponentList(dst, src []*hcl.Component, bundleSource string) []*hcl.Component {
	for _, srcComp := range src {
		contains := false
		for _, dstComp := range dst {
			if srcComp.Name == dstComp.Name {
				contains = true
				break
			}
		}
		if contains {
			continue
		}
		// Clone
		compCopy := *srcComp
		compCopy.FromBundleSource = bundleSource
		dst = append(dst, &compCopy)
	}
	return dst
}
