package tools

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/adk/v2/tool/skilltoolset/skill"
)

// nameRule is how app and skill names look: lower-case words joined by
// hyphens, so a name can't reach outside the skills folder.
var nameRule = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

type skillName struct {
	App   string `json:"app"`
	Skill string `json:"skill"`
}

type skillText struct {
	Description  string `json:"description"`
	Instructions string `json:"instructions"`
}

type newSkill struct {
	skillName
	skillText
}

type skillList struct {
	Skills []string `json:"skills"` // "app/skill: description"
}

// listSkills lists every skill with its description.
func (d Device) listSkills(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
	found, err := fs.Glob(os.DirFS(d.Skills), "*/*/SKILL.md")
	if err != nil {
		return nil, nil, err
	}
	list := skillList{Skills: []string{}}
	for _, file := range found {
		parts := strings.Split(file, "/") // app, skill, SKILL.md
		app, name := parts[0], parts[1]
		about, err := d.skillsOf(app).LoadFrontmatter(ctx, name)
		if err != nil {
			return nil, nil, err
		}
		list.Skills = append(list.Skills, fmt.Sprintf("%s/%s: %s", app, name, about.Description))
	}
	return nil, list, nil
}

// readSkill reads one skill, in the shape write_skill takes it back.
func (d Device) readSkill(ctx context.Context, _ *mcp.CallToolRequest, in skillName) (*mcp.CallToolResult, any, error) {
	if err := checkNames(in); err != nil {
		return nil, nil, err
	}
	skills := d.skillsOf(in.App)
	about, err := skills.LoadFrontmatter(ctx, in.Skill)
	if errors.Is(err, skill.ErrSkillNotFound) {
		return nil, nil, noSkill(in)
	}
	if err != nil {
		return nil, nil, err
	}
	steps, err := skills.LoadInstructions(ctx, in.Skill)
	if err != nil {
		return nil, nil, err
	}
	return nil, skillText{Description: about.Description, Instructions: steps}, nil
}

// writeSkill writes a skill, replacing one of the same name.
func (d Device) writeSkill(_ context.Context, _ *mcp.CallToolRequest, in newSkill) (*mcp.CallToolResult, any, error) {
	if err := checkNames(in.skillName); err != nil {
		return nil, nil, err
	}
	text, err := skill.Build(&skill.Frontmatter{Name: in.Skill, Description: in.Description}, "\n"+in.Instructions+"\n")
	if err != nil {
		return nil, nil, err
	}
	folder := filepath.Join(d.Skills, in.App, in.Skill)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(filepath.Join(folder, "SKILL.md"), text, 0o644); err != nil {
		return nil, nil, err
	}
	return said("Wrote the skill %s for %s.", in.Skill, in.App), nil, nil
}

// deleteSkill deletes one skill.
func (d Device) deleteSkill(_ context.Context, _ *mcp.CallToolRequest, in skillName) (*mcp.CallToolResult, any, error) {
	if err := checkNames(in); err != nil {
		return nil, nil, err
	}
	folder := filepath.Join(d.Skills, in.App, in.Skill)
	if _, err := os.Stat(folder); errors.Is(err, fs.ErrNotExist) {
		return nil, nil, noSkill(in)
	}
	if err := os.RemoveAll(folder); err != nil {
		return nil, nil, err
	}
	// The app's folder goes with its last skill; Remove leaves one that isn't
	// empty yet.
	os.Remove(filepath.Join(d.Skills, in.App))
	return said("Deleted the skill %s for %s.", in.Skill, in.App), nil, nil
}

func noSkill(n skillName) error {
	return fmt.Errorf("There is no skill called %s for %s.", n.Skill, n.App)
}

// skillsOf reads one app's skills.
func (d Device) skillsOf(app string) skill.Source {
	return skill.NewFileSystemSource(os.DirFS(filepath.Join(d.Skills, app)))
}

// checkNames keeps the names the model gives inside the skills folder.
func checkNames(n skillName) error {
	if !nameRule.MatchString(n.App) {
		return errors.New("An app name is lower-case words joined by hyphens, such as visual-studio-code.")
	}
	if !nameRule.MatchString(n.Skill) {
		return errors.New("A skill name is lower-case words joined by hyphens, such as open-a-folder.")
	}
	return nil
}

// said is a tool result that is one line of text.
func said(format string, args ...any) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: fmt.Sprintf(format, args...)}}}
}
