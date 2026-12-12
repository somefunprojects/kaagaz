package reviewdoc

// Adversarial review of M3 as built (ruling R25). Class: changes outside
// the stated task, and files created and never added: the word matching
// says "in the task" or "named" for the wrong reason, or "outside" of what
// the task names in the usual Go spelling.

import (
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
	"github.com/somefunprojects/kaagaz/review/wsfacts"
)

const (
	zzM3bConfigOld = "package config\n\ntype Config struct{ Port int }\n\nfunc (c *Config) Validate() error {\n\treturn nil\n}\n"
	zzM3bConfigNew = "package config\n\ntype Config struct{ Port int }\n\ntype portError struct{ port int }\n\nfunc (e *portError) Error() string {\n\treturn \"bad port\"\n}\n\nfunc (c *Config) Validate() error {\n\tif c.Port <= 0 {\n\t\treturn &portError{c.Port}\n\t}\n\treturn nil\n}\n"
	zzM3bChargeOld = "package billing\n\nfunc charge(cents int) string {\n\tif err := send(cents); err != nil {\n\t\treturn err.Error()\n\t}\n\treturn \"\"\n}\n\nfunc send(int) error { return nil }\n"
	zzM3bChargeNew = "package billing\n\nfunc charge(cents int) string {\n\tif err := send(cents * 100); err != nil {\n\t\treturn \"failed: \" + err.Error()\n\t}\n\treturn \"\"\n}\n\nfunc send(int) error { return nil }\n"
)

func zzM3bTaskDoc(t *testing.T, task string) *Doc {
	t.Helper()
	base := tree{"config/config.go": []byte(zzM3bConfigOld), "billing/charge.go": []byte(zzM3bChargeOld)}
	target := tree{"config/config.go": []byte(zzM3bConfigNew), "billing/charge.go": []byte(zzM3bChargeNew)}
	d, err := Build(build(t, gounits.Split(synth(t, "base1", base, target))), nil, Options{Task: task})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Covered(); err != nil {
		t.Fatalf("not proved: %v", err)
	}
	return d
}

// class: wrong fact, noise. A task names a method the way Go programmers
// and go doc do: Config.Validate, config.Validate, config.Config.Validate.
// "." is kept inside a task word (for paths), so no word of the text is
// "Validate" and the very function the task asks for is flagged "outside
// the stated task", with everything else: the flag then tells nothing.
func TestZZReviewM3bTaskNamesAMethodByItsQualifiedName(t *testing.T) {
	for _, task := range []string{
		"Make Config.Validate reject a port that is zero or negative.",
		"Make config.Validate reject a port that is zero or negative.",
		"config.Config.Validate must reject bad ports",
	} {
		d := zzM3bTaskDoc(t, task)
		it := find(t, d, "config/config.go", "c.Port <= 0")
		if it.Task == nil || it.Task.Outside || hasSignal(it, SignalOutsideTask) {
			t.Errorf("task %q: func (Config) Validate is called outside the task: %+v, %v", task, it.Task, it.Reasons)
		}
	}
}

// class: off-task change not flagged (linked for the wrong reason). The
// task is about config.go. The agent also changed what billing charges
// (cents * 100). The in-task change declares a method Error on its own
// error type, and the billing line calls err.Error() on another type: the
// name index links them by the method name, so the billing change is "in
// the stated task: shares Error with config/config.go" and is not flagged.
// A method name shared across unrelated types (Error, String, Close) links
// nearly every item of a large change within two steps.
func TestZZReviewM3bOffTaskChangeLinkedByAMethodName(t *testing.T) {
	d := zzM3bTaskDoc(t, "Validate the port in config.go")
	in := find(t, d, "config/config.go", "c.Port <= 0")
	if in.Task == nil || in.Task.Outside {
		t.Fatalf("fixture: Validate is outside the task: %+v", in.Task)
	}
	it := find(t, d, "billing/charge.go", "cents * 100")
	if it.Task == nil || !it.Task.Outside || !hasSignal(it, SignalOutsideTask) || it.Lane != Decisions {
		t.Errorf("billing/charge.go changes what is charged and the task is about config.go: task %+v, lane %v, reasons %v; want %q",
			it.Task, it.Lane, it.Reasons, SignalOutsideTask)
	}
}

// class: a created file never added, excused by another file's name. The
// summary says the agent fixed cmd/app's main.go, by its base name, as
// summaries do. It also left tools/scratch/main.go behind, never added.
// "Named in the task or summary" matches on the base name alone, so the
// scratch file is "not added to git, but named" (no suspicion) and "in the
// stated task", although the main.go the summary means is the tracked one
// that changed.
func TestZZReviewM3bUntrackedFileExcusedByAnotherFilesBaseName(t *testing.T) {
	base := tree{"cmd/app/main.go": []byte("package main\n\nfunc main() {\n\trun(1)\n}\n\nfunc run(retries int) {}\n")}
	target := tree{
		"cmd/app/main.go":       []byte("package main\n\nfunc main() {\n\trun(3)\n}\n\nfunc run(retries int) {}\n"),
		"tools/scratch/main.go": []byte("package main\n\nfunc main() {\n\tprintln(\"try\")\n}\n"),
	}
	facts := &wsfacts.Facts{}
	facts.SetTracked("cmd/app/main.go")
	d, err := Build(build(t, gounits.Split(synth(t, "base1", base, target))), nil,
		Options{Summary: "Fixed the retry count in main.go.", Facts: facts})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Covered(); err != nil {
		t.Fatalf("not proved: %v", err)
	}
	it := find(t, d, "tools/scratch/main.go", "println")
	if !hasSignal(it, SignalUntracked) || it.Lane != Decisions {
		t.Errorf("tools/scratch/main.go was created and never added; the summary's main.go is cmd/app/main.go, which changed: lane %v, reasons %v; want %q",
			it.Lane, it.Reasons, SignalUntracked)
	}
}
