package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/i2y/ramune/internal/cliflag"
	rslintconfig "github.com/i2y/ramune/internal/rslint/config"
	"github.com/i2y/ramune/internal/rslint/config/discovery"
	configlint "github.com/i2y/ramune/internal/rslint/config/lint"
	"github.com/i2y/ramune/internal/rslint/config/target"
	"github.com/i2y/ramune/internal/rslint/linter"
	lintloader "github.com/i2y/ramune/internal/rslint/linter/loader"
	programloader "github.com/i2y/ramune/internal/rslint/program/loader"
	"github.com/i2y/ramune/internal/rslint/rule"
	"github.com/i2y/ramune/internal/rslint/rules"
	rast "github.com/i2y/ramune/internal/rslint/shim/ast"
	rscanner "github.com/i2y/ramune/internal/rslint/shim/scanner"
	rtspath "github.com/i2y/ramune/internal/rslint/shim/tspath"
	rvfs "github.com/i2y/ramune/internal/rslint/shim/vfs"
	rslintutils "github.com/i2y/ramune/internal/rslint/utils"
)

func lintCmd(args []string) {
	fset := flag.NewFlagSet("lint", flag.ExitOnError)
	fix := fset.Bool("fix", false, "automatically fix lint issues")
	initConfig := fset.Bool("init", false, "create rslint.config.ts, or migrate rslint.json to it")
	cliflag.Parse(fset, args)
	if *initConfig {
		cwd, err := os.Getwd()
		if err == nil {
			err = rslintconfig.InitDefaultConfig(cwd)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		return
	}
	os.Exit(runLint(context.Background(), fset.Args(), *fix, os.Stderr))
}

// lintInputs are the command-line inputs as rslint's target selection splits
// them.
type lintInputs struct {
	files           []string
	dirs            []string
	globRoots       []rslintconfig.DirectoryIdentity
	scanDirectories map[string][]string
}

// runLint lints the files that inputs name (by default the current
// directory) the way the rslint CLI does: it discovers the rslint configs,
// selects the targets, loads their Programs and runs rslint's lint pipeline,
// or its autofix pipeline with fix. It prints the diagnostics to w and
// returns the exit code.
func runLint(ctx context.Context, inputs []string, fix bool, w io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintf(w, "error: %v\n", err)
		return 1
	}
	wd, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	cwd := rtspath.NormalizePath(wd)
	fs := rslintutils.NewCachedDiskFS()

	var in lintInputs
	if len(inputs) > 0 {
		selection, err := target.SelectInputs(ctx, fs, wd, inputs)
		if err != nil {
			return fail(err)
		}
		in = lintInputs{
			files:           append(selection.Files, selection.Unmatched...),
			dirs:            selection.Directories,
			globRoots:       rslintconfig.ResolveDirectoryIdentities(selection.GlobRoots, fs),
			scanDirectories: selection.ScanDirectories,
		}
	}

	configs := newRslintConfigLoader()
	catalog, err := discoverLintConfigs(ctx, fs, configs, cwd, in, w)
	if err != nil {
		return fail(err)
	}

	// From here on this follows handleLintCommand in rslint's
	// cmd/rslint/lint_command.go, without the options ramune lint does not
	// offer: type checking, --rule, suppressions, output formats and ESLint
	// plugins.
	ruleCatalog := rules.All()
	currentDirectory := cwd
	var rslintConfig rslintconfig.RslintConfig
	// configMap holds the configs of automatic discovery by directory; an
	// explicit (here: the default) config is rslintConfig instead.
	var configMap map[string]rslintconfig.RslintConfig
	var configTargetScopes map[string]target.OwnerScope
	configDirectories := catalog.ConfigDirectories()
	if catalog.Explicit {
		if len(configDirectories) != 1 {
			return fail(fmt.Errorf("explicit config catalog contains %d configs, want exactly one", len(configDirectories)))
		}
		currentDirectory = configDirectories[0]
		rslintConfig = slices.Clone(catalog.Configs[currentDirectory])
	} else {
		configMap = make(map[string]rslintconfig.RslintConfig, len(catalog.Configs))
		configTargetScopes = make(map[string]target.OwnerScope, len(catalog.Scopes))
		for _, dir := range configDirectories {
			configMap[dir] = slices.Clone(catalog.Configs[dir])
			if scope, ok := catalog.Scopes[dir]; ok {
				scope.ExplicitFiles = slices.Clone(scope.ExplicitFiles)
				configTargetScopes[dir] = scope
			}
		}
	}
	targetConfigMap := cloneConfigMap(configMap)
	targetRslintConfig := slices.Clone(rslintConfig)

	var optionErrors []rslintconfig.ResolvedRuleOptionsError
	configMap, rslintConfig, optionErrors = rslintconfig.ValidateResolvedRuleOptions(configMap, rslintConfig, ruleCatalog)
	if len(optionErrors) > 0 {
		for _, optionError := range optionErrors {
			fmt.Fprintf(w, "error: %s\n", optionError.Error())
		}
		return 1
	}

	projectConfigs := targetConfigMap
	if projectConfigs == nil {
		projectConfigs = map[string]rslintconfig.RslintConfig{currentDirectory: targetRslintConfig}
	}
	projectScope := programloader.Targeted
	if isBroadProjectLoadScope(in.files, in.dirs, cwd, fs.UseCaseSensitiveFileNames()) {
		projectScope = programloader.ActiveOwners
	}
	projectRequest := programloader.ProjectBuildRequest{
		Configs: projectConfigs,
		Scope:   projectScope,
		OneShot: !fix,
	}
	pathSpaces := catalog.PathSpaces
	if pathSpaces != nil {
		pathSpaces = pathSpaces.WithConfigBases(projectConfigs, fs)
	}

	targetDirectories := catalog.TargetDirectories
	if len(in.globRoots) > 0 {
		// Glob roots govern config discovery; only literal directory inputs
		// authorize recursive lint-target walking.
		targetDirectories = rslintconfig.ResolveDirectoryIdentities(in.dirs, fs)
	}
	targetPlan, err := target.Resolve(target.Request{
		ConfigMap:       targetConfigMap,
		Config:          targetRslintConfig,
		ConfigDirectory: currentDirectory,
		ScanRoot:        cwd,
		OwnerScopes:     configTargetScopes,
		FS:              fs,
		Files:           catalog.TargetFiles,
		ScanDirectories: in.scanDirectories,
		Directories:     targetDirectories,
		GitPolicy:       catalog.GitPolicy,
		PathSpaces:      pathSpaces,
	})
	if err != nil {
		return fail(err)
	}
	configResolver := configlint.NewResolver(configlint.ResolverOptions{
		ConfigsByOwner:       configMap,
		Config:               rslintConfig,
		ConfigDirectory:      currentDirectory,
		DefaultRootDirectory: cwd,
		Catalog:              ruleCatalog,
		PathSpaces:           targetPlan.PathSpaces(),
		GitPolicy:            targetPlan.GitPolicy(),
		FS:                   fs,
	})
	projectPolicies, _, err := configResolver.ResolveProjectPolicies(targetPlan.Files, false)
	if err != nil {
		return fail(err)
	}
	projectRequest.Targets = targetPlan
	projectRequest.Policies = projectPolicies
	// Freeze IO before constructing source and metadata caches: every
	// generation reads the same planned physical inputs.
	sourceFS, err := programloader.WithFrozenIO(fs, targetPlan.PathSpaces(), targetPlan.Files)
	if err != nil {
		return fail(err)
	}
	programSession := programloader.NewSession(sourceFS)

	// createPrograms rebuilds the Programs against one immutable VFS
	// generation and binds the stable target plan to them again: a target can
	// move between Programs when in-memory fixes change the import graph.
	createPrograms := func(session *programloader.Session, request programloader.ProjectBuildRequest) (programloader.LoadResult, error) {
		defer func() {
			session.ReleaseBuildCache()
			session.InvalidateSourceSnapshots()
		}()
		rebuilt, err := session.BuildProjects(request)
		if err != nil {
			return programloader.LoadResult{}, err
		}
		return session.LoadCLI(rebuilt, request.Targets, currentDirectory, false)
	}
	generationForBinding := func(binding programloader.LoadResult, generationFS rvfs.FS) linter.Generation {
		fileConfigResolver := configResolver.WithSourceMappings(binding.LintTargetBySourcePath, generationFS, true)
		return linter.Generation{
			Native: linter.NativeGeneration{
				Programs:         binding.Programs,
				TargetsByProgram: binding.TargetsByProgram,
				RulesForFile: func(sourceFile *rast.SourceFile) []rule.ConfiguredRule {
					return fileConfigResolver.EnabledRulesForSourcePath(sourceFile.FileName())
				},
				Cwd: cwd,
			},
			Target: linter.TargetProjection{
				Path: func(sourcePath string) string {
					if lintTarget, ok := target.LookupSourceTarget(binding.LintTargetBySourcePath, sourcePath, generationFS); ok {
						return lintTarget.Path
					}
					return sourcePath
				},
				ReadText: func(path string, source rast.SourceFileLike) (string, error) {
					return rslintutils.RestoreSourceBOM(generationFS, path, source.Text())
				},
			},
			ProgramRootIdentities: binding.ProgramRootIdentities,
		}
	}
	provider := &lintGenerationProvider{
		initial: func(context.Context) (programloader.LoadResult, rvfs.FS, error) {
			binding, err := createPrograms(programSession, projectRequest)
			if err != nil {
				return programloader.LoadResult{}, nil, err
			}
			return binding, programSession.FS(), nil
		},
		rebuild: func(ctx context.Context, snapshot linter.SourceSnapshot) (programloader.LoadResult, rvfs.FS, error) {
			if err := ctx.Err(); err != nil {
				return programloader.LoadResult{}, nil, err
			}
			files := snapshot.Files()
			overrides := make(map[string]string, len(files)*2)
			for _, file := range files {
				path := rtspath.NormalizePath(file.Path)
				overrides[path] = file.Text
				if realPath := sourceFS.Realpath(path); realPath != "" {
					overrides[rtspath.NormalizePath(realPath)] = file.Text
				}
			}
			roundSession := programloader.NewSession(rslintutils.NewOverlayVFS(sourceFS, overrides))
			roundRequest := projectRequest
			roundRequest.IncludeProgramRootIdentities = false
			binding, err := createPrograms(roundSession, roundRequest)
			if err != nil {
				return programloader.LoadResult{}, nil, err
			}
			if err := ctx.Err(); err != nil {
				return programloader.LoadResult{}, nil, err
			}
			return binding, roundSession.FS(), nil
		},
		generation: generationForBinding,
	}
	// Fixing needs one coherent source-identity boundary; plain linting
	// admits disjoint bindings independently.
	if !fix {
		provider.loads = func(context.Context) ([]programloader.ProgramLoad, rvfs.FS, error) {
			planRequest := projectRequest
			planRequest.OneShot = true
			loads, err := programSession.PlanLoads(planRequest, currentDirectory, false)
			if err != nil || len(loads) == 0 {
				return nil, nil, err
			}
			lintloader.ReleaseSnapshotsWhenComplete(loads, programSession)
			return loads, programSession.FS(), nil
		}
	}

	var demand linter.ArtifactDemand
	if fix {
		demand.Native = rule.EditDemandAutofix
	}
	observationPolicy := linter.ObservationPolicy{
		Demand:        demand,
		Plugin:        linter.PluginConcurrentJoined,
		PluginFailure: linter.PluginKeepPartialWithSynthetic,
	}
	var request linter.PipelineRequest
	if fix {
		request = linter.NewAutofixRequestWithCommitter(
			provider,
			newLintFixCommitter(targetPlan.Files),
			observationPolicy,
			linter.AutofixPolicy{VerifyAfterLastRound: true},
			nil,
		)
	} else {
		observationPolicy.ProgramExecution = linter.ProgramComplete
		request = linter.NewLintRequest(provider, observationPolicy, nil)
	}
	result, err := linter.RunPipeline(ctx, request)
	if err != nil {
		if _, fixing := result.AppliedFixes(); fixing {
			return fail(fmt.Errorf("applying fixes: %w", err))
		}
		return fail(err)
	}
	diags, complete := result.Observation.CompleteDiagnostics()
	if !complete {
		return fail(errors.New("lint returned an incomplete observation"))
	}
	initial := result.Observation
	fixed := 0
	if applied, ok := result.AppliedFixes(); ok {
		initial = applied.Initial
		for _, round := range applied.Rounds {
			fixed += round.AppliedDiagnostics
		}
	}

	comparePaths := rtspath.ComparePathsOptions{CurrentDirectory: cwd, UseCaseSensitiveFileNames: true}
	for _, outcome := range targetPlan.ExplicitFileOutcomes {
		rel := rtspath.ConvertToRelativePath(outcome.Path, comparePaths)
		switch {
		case outcome.Ignored:
			fmt.Fprintf(w, "warning: %s is ignored because of a matching ignore pattern\n", rel)
		case !outcome.Exists:
			fmt.Fprintf(w, "warning: %s was not found, skipping\n", rel)
		}
	}
	linter.StableSortDiagnosticsByFileAndStart(diags)
	errorCount := 0
	for _, d := range diags {
		severity := "warning"
		if d.Severity == rule.SeverityError {
			severity = "error"
			errorCount++
		}
		if d.SourceFile != nil {
			line, col := rscanner.GetECMALineAndUTF16CharacterOfPosition(d.SourceFile, d.Range.Pos())
			fmt.Fprintf(w, "%s(%d,%d): %s [%s] %s\n", d.FilePath, line+1, col+1, d.Message.Description, d.RuleName, severity)
		} else {
			fmt.Fprintf(w, "%s: %s [%s] %s\n", d.FilePath, d.Message.Description, d.RuleName, severity)
		}
	}
	if fixed > 0 {
		fmt.Fprintf(w, "✓ fixed %d issue(s)\n", fixed)
	}
	if errorCount > 0 {
		return 1
	}
	if len(diags) == 0 {
		linted := initial.Native.Lint.LintedFileCount
		if linted == 0 {
			fmt.Fprintln(w, "No JS/TS files found")
			return 1
		}
		fmt.Fprintf(w, "✓ %d file(s) linted, no issues\n", linted)
	}
	return 0
}

// discoverLintConfigs runs rslint's config discovery for the inputs, as
// discoverCLIConfigCatalog in rslint's cmd/rslint/ipc_cli.go does. When no
// config governs them, it lints with defaultLintConfig instead of failing
// like rslint.
func discoverLintConfigs(ctx context.Context, fs rvfs.FS, configs *rslintConfigLoader, cwd string, in lintInputs, w io.Writer) (*discovery.ConfigCatalog, error) {
	request := discovery.ConfigDiscoveryRequest{
		CWD:         cwd,
		Directories: rslintconfig.ResolveDirectoryIdentities(in.dirs, fs),
		ImplicitCWD: len(in.files) == 0 && len(in.dirs) == 0,
	}
	if len(in.globRoots) > 0 {
		request.RecursiveDirectories = request.Directories
		request.Directories = append(request.Directories, in.globRoots...)
		request.LimitDirectoryWalkToFiles = true
	}
	for _, filePath := range in.files {
		roots, scanned := in.scanDirectories[filePath]
		request.Files = append(request.Files, discovery.DiscoveryFile{
			PathIdentity:    rslintconfig.FreezeFileIdentity(filePath, fs),
			Explicit:        !scanned,
			ScanDirectories: roots,
		})
	}
	catalog, err := discovery.DiscoverAutomatic(ctx, fs, configs, request)
	if err != nil {
		var allFailed *discovery.AllConfigsFailedError
		if errors.As(err, &allFailed) {
			printConfigFailures(w, allFailed.Failures)
		}
		return nil, err
	}
	printConfigFailures(w, catalog.Failures)
	if failure := catalog.AllConfigsFailedError(); failure != nil {
		return nil, failure
	}
	if len(catalog.Configs) > 0 {
		return catalog, nil
	}

	for _, name := range []string{"rslint.json", "rslint.jsonc"} {
		if _, err := os.Stat(filepath.Join(filepath.FromSlash(cwd), name)); err == nil {
			return nil, fmt.Errorf("%s is no longer read; run `ramune lint --init` to migrate it to rslint.config.ts", name)
		}
	}
	defaultConfig, err := configs.defaultConfig(ctx, cwd)
	if err != nil {
		return nil, err
	}
	return discovery.LoadExplicitConfig(ctx, fs, nil, discovery.ExplicitConfigRequest{
		CWD:                       cwd,
		Config:                    defaultConfig,
		ConfigDirectory:           cwd,
		TargetFiles:               append([]discovery.DiscoveryFile(nil), request.Files...),
		TargetDirectories:         append([]rslintconfig.DirectoryIdentity(nil), request.Directories...),
		RecursiveDirectories:      request.RecursiveDirectories,
		LimitDirectoryWalkToFiles: request.LimitDirectoryWalkToFiles,
	})
}

func printConfigFailures(w io.Writer, failures []discovery.ConfigFailure) {
	for _, failure := range failures {
		fmt.Fprintf(w, "warning: skipping config %s: %s\n", failure.Path, failure.Message)
	}
}

func cloneConfigMap(configMap map[string]rslintconfig.RslintConfig) map[string]rslintconfig.RslintConfig {
	if configMap == nil {
		return nil
	}
	cloned := make(map[string]rslintconfig.RslintConfig, len(configMap))
	for dir, config := range configMap {
		cloned[dir] = slices.Clone(config)
	}
	return cloned
}

// isBroadProjectLoadScope reports whether the inputs cover the current
// directory, so that loading every active owner's projects is cheaper than
// targeting them.
func isBroadProjectLoadScope(allowFiles, allowDirs []string, currentDirectory string, useCaseSensitive bool) bool {
	if len(allowDirs) == 0 {
		return len(allowFiles) == 0
	}
	options := rtspath.ComparePathsOptions{
		CurrentDirectory:          currentDirectory,
		UseCaseSensitiveFileNames: useCaseSensitive,
	}
	for _, directory := range allowDirs {
		if rtspath.ContainsPath(directory, currentDirectory, options) {
			return true
		}
	}
	return false
}

// lintGenerationProvider is rslint's cliGenerationProvider: it projects the
// pipeline's immutable in-memory snapshot onto an overlay and rebuilds the
// Programs for it. It never owns fix rounds or writes to disk.
type lintGenerationProvider struct {
	initial    func(context.Context) (programloader.LoadResult, rvfs.FS, error)
	loads      func(context.Context) ([]programloader.ProgramLoad, rvfs.FS, error)
	rebuild    func(context.Context, linter.SourceSnapshot) (programloader.LoadResult, rvfs.FS, error)
	generation func(programloader.LoadResult, rvfs.FS) linter.Generation
}

func (p *lintGenerationProvider) AcquireGeneration(ctx context.Context, snapshot linter.SourceSnapshot) (linter.Generation, linter.ReleaseFunc, error) {
	if err := ctx.Err(); err != nil {
		return linter.Generation{}, nil, err
	}
	if snapshot.Empty() && p.initial != nil {
		binding, fsys, err := p.initial(ctx)
		if err != nil {
			return linter.Generation{}, nil, err
		}
		p.initial = nil
		return p.generation(binding, fsys), nil, nil
	}
	binding, fsys, err := p.rebuild(ctx, snapshot)
	if err != nil {
		return linter.Generation{}, nil, fmt.Errorf("rebuild lint generation: %w", err)
	}
	if len(binding.Programs) == 0 {
		return linter.Generation{}, nil, errors.New("rebuild lint generation: no programs returned")
	}
	return p.generation(binding, fsys), nil, nil
}

func (p *lintGenerationProvider) PlanGeneration(ctx context.Context, snapshot linter.SourceSnapshot) (linter.GenerationPlan, error) {
	var plan linter.GenerationPlan
	if err := ctx.Err(); err != nil {
		return plan, err
	}
	if snapshot.Empty() && p.initial != nil && p.loads != nil {
		loadsFn := p.loads
		p.loads = nil
		loads, fsys, err := loadsFn(ctx)
		if err != nil {
			return plan, err
		}
		if len(loads) > 0 {
			p.initial = nil
			plan.Loads = lintloader.GenerationLoads(loads, fsys, p.generation)
		}
	}
	if len(plan.Loads) == 0 {
		plan.Loads = []linter.GenerationLoad{{Acquire: func(ctx context.Context) (linter.Generation, linter.ReleaseFunc, error) {
			return p.AcquireGeneration(ctx, snapshot)
		}}}
	}
	return plan, nil
}

// lintFixCommitter is rslint's cliFinalChangeCommitter: the one write to
// disk after all fix rounds have run in memory.
type lintFixCommitter struct {
	canonicalByPath map[string]string
}

func newLintFixCommitter(files []target.File) lintFixCommitter {
	paths := make(map[string]string, len(files))
	for _, file := range files {
		paths[rslintconfig.ExactPathID(file.Path)] = rtspath.NormalizePath(file.CanonicalPath)
	}
	return lintFixCommitter{canonicalByPath: paths}
}

func (c lintFixCommitter) CommitFinalChanges(ctx context.Context, changes []linter.FileChange) (linter.CommitResult, error) {
	var result linter.CommitResult
	// Check every change before the first write: multi-file replacement
	// cannot be atomic, but stale input must not cause a partial commit.
	var preflightErrors []error
	destinations := make([]string, len(changes))
	for i, change := range changes {
		if err := ctx.Err(); err != nil {
			preflightErrors = append(preflightErrors, err)
			break
		}
		physical, selected := c.canonicalByPath[rslintconfig.ExactPathID(change.Path)]
		if !selected {
			preflightErrors = append(preflightErrors, fmt.Errorf("fix target %q is not a selected lint target", change.Path))
			continue
		}
		destinations[i] = physical
		current, ok := rslintutils.ReadDiskFileWithBOM(physical)
		if !ok {
			preflightErrors = append(preflightErrors, fmt.Errorf("read fix target %q", change.Path))
			continue
		}
		if current != change.Before {
			preflightErrors = append(preflightErrors, fmt.Errorf("fix target %q changed after lint generation", change.Path))
		}
	}
	if err := errors.Join(preflightErrors...); err != nil {
		return result, err
	}
	var writeErrors []error
	for i, change := range changes {
		if err := ctx.Err(); err != nil {
			writeErrors = append(writeErrors, err)
			break
		}
		if err := os.WriteFile(destinations[i], []byte(change.After), 0o644); err != nil {
			writeErrors = append(writeErrors, fmt.Errorf("write fixed file %q: %w", change.Path, err))
			continue
		}
		result.ConfirmedPaths = append(result.ConfirmedPaths, change.Path)
	}
	return result, errors.Join(writeErrors...)
}
