package tools

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSkillNames(t *testing.T) {
	for _, name := range []string{"", "..", "../x", "a/b", "Open", "open--app", "-open", "open-"} {
		if checkNames(skillName{App: name, Skill: "ok"}) == nil {
			t.Errorf("the app name %q passes", name)
		}
		if checkNames(skillName{App: "ok", Skill: name}) == nil {
			t.Errorf("the skill name %q passes", name)
		}
	}
	if err := checkNames(skillName{App: "visual-studio-code", Skill: "open-a-folder-2"}); err != nil {
		t.Error(err)
	}
}

// A skill written is read back and listed as written, and gone once deleted.
func TestSkills(t *testing.T) {
	d := Device{Skills: t.TempDir()}
	name := skillName{App: "settings", Skill: "turn-on-wifi"}
	text := skillText{Description: "When wifi is off: turn it on.", Instructions: "1. Open Network.\n2. Tap Wi-Fi."}
	if _, _, err := d.writeSkill(t.Context(), nil, newSkill{name, text}); err != nil {
		t.Fatal(err)
	}
	_, got, err := d.readSkill(t.Context(), nil, name)
	if err != nil || got != text {
		t.Fatalf("read back %+v, %v; want %+v", got, err, text)
	}
	list := func() []string {
		_, got, err := d.listSkills(t.Context(), nil, struct{}{})
		if err != nil {
			t.Fatal(err)
		}
		return got.(skillList).Skills
	}
	if got := list(); !slices.Equal(got, []string{"settings/turn-on-wifi: When wifi is off: turn it on."}) {
		t.Errorf("lists %q", got)
	}
	if _, _, err := d.deleteSkill(t.Context(), nil, name); err != nil {
		t.Fatal(err)
	}
	if got := list(); len(got) != 0 {
		t.Errorf("lists %q after the delete", got)
	}
	if _, err := os.Stat(filepath.Join(d.Skills, name.App)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the app's empty folder stays: %v", err)
	}
	want := "There is no skill called turn-on-wifi for settings."
	if _, _, err := d.deleteSkill(t.Context(), nil, name); err == nil || err.Error() != want {
		t.Errorf("deleting it again gave %v", err)
	}
	if _, _, err := d.readSkill(t.Context(), nil, name); err == nil || err.Error() != want {
		t.Errorf("reading it after the delete gave %v", err)
	}
}
