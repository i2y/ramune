package loader

import (
	"github.com/i2y/ramune/internal/rslint/shim/tsoptions"
	"github.com/i2y/ramune/internal/rslint/shim/tspath"
	rslintconfig "github.com/i2y/ramune/internal/rslint/config"
	"github.com/i2y/ramune/internal/rslint/config/target"
	"github.com/i2y/ramune/internal/rslint/utils"
)

// discoverServiceProjects adds only directly selected configs to the existing
// construction plan. Unmatched targets get an empty candidate list and remain
// gaps even if some other target's Program imports their source files.
func (s *Session) discoverServiceProjects(
	plan *projectPlan,
	targets target.Plan,
	policies map[target.File]rslintconfig.ProjectPolicy,
) error {
	if len(policies) == 0 {
		return nil
	}
	var discovery *utils.TypeScriptProjectDiscovery
	var projects map[string][]int
	for _, file := range targets.Files {
		root := policies[file].ServiceRootDirectory
		if root == "" {
			continue
		}
		if discovery == nil {
			discovery = utils.NewTypeScriptProjectDiscovery(s.FS(), func(path string) (*tsoptions.ParsedCommandLine, error) {
				return s.context.parseConfig(tspath.GetDirectoryPath(path), path)
			})
			projects = make(map[string][]int)
		}
		parsed, err := discovery.Find(file.Path, root)
		if err != nil {
			return err
		}
		if plan.targetProjects == nil {
			plan.targetProjects = make(map[target.File][]int)
		}
		plan.targetProjects[file] = nil
		if parsed == nil {
			continue
		}
		path := tspath.NormalizePath(parsed.ConfigName())
		indexes, exists := projects[path]
		if !exists {
			indexes = []int{len(plan.specs)}
			projects[path] = indexes
			plan.specs = append(plan.specs, projectSpec{
				tsconfigPath: path, programCwd: tspath.GetDirectoryPath(path),
				parsed: parsed, sourceReferences: true,
			})
		}
		plan.targetProjects[file] = indexes
	}
	return nil
}
