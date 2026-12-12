package reviewdoc

// Third adversarial review of M3 (ruling R25). Class, again: an off-task
// change linked to the task through a name that names something else.
// Round 2 found it through err.Error(); the fix refuses a fixed list of
// method names (commonMethods) and methods with several receivers. The
// name index is still bare identifiers of changed lines against bare
// declared names, so any name not on the list links as before.

import (
	"testing"

	"github.com/somefunprojects/kaagaz/review/gounits"
)

func TestZZReviewM3cOffTaskChangeLinkedByANameNotOnTheList(t *testing.T) {
	const task = "Validate the port in config.go"
	const chargeOld = "package billing\n\nfunc charge(o order, cents int) error {\n\tif err := check(o); err != nil {\n\t\treturn err\n\t}\n\treturn send(cents)\n}\n"
	for _, c := range []struct{ name, configNew, chargeNew, why string }{
		// The in-task file gains a constructor New; the billing change
		// calls errors.New: another package's function.
		{"a function name used through another package (errors.New)",
			"package config\n\ntype Config struct{ Port int }\n\nfunc New() *Config {\n\treturn &Config{Port: 80}\n}\n\nfunc (c *Config) Validate() error {\n\tif c.Port <= 0 {\n\t\treturn errBad\n\t}\n\treturn nil\n}\n",
			"package billing\n\nfunc charge(o order, cents int) error {\n\tif err := check(o); err != nil {\n\t\treturn errors.New(\"bad order\")\n\t}\n\treturn send(cents * 100)\n}\n",
			"errors.New is not config.New"},
		// The in-task method is Validate, on Config; the billing change
		// calls Validate on an order. One receiver type in the change set
		// has a Validate, and the name is not on the list.
		{"a method name of an unrelated type (order.Validate)",
			zzM3bConfigNew,
			"package billing\n\nfunc charge(o order, cents int) error {\n\tif err := o.Validate(); err != nil {\n\t\treturn err\n\t}\n\treturn send(cents * 100)\n}\n",
			"o is an order, not a Config"},
		// No call at all: a local variable of the billing change has the
		// name of a function the in-task file declares.
		{"a local variable with the name of an in-task function",
			"package config\n\ntype Config struct{ Port int }\n\nfunc total(c *Config) int {\n\treturn c.Port\n}\n\nfunc (c *Config) Validate() error {\n\tif total(c) <= 0 {\n\t\treturn errBad\n\t}\n\treturn nil\n}\n",
			"package billing\n\nfunc charge(o order, cents int) error {\n\tif err := check(o); err != nil {\n\t\treturn err\n\t}\n\ttotal := cents * 100\n\treturn send(total)\n}\n",
			"total is a local variable of charge"},
	} {
		t.Run(c.name, func(t *testing.T) {
			base := tree{"config/config.go": []byte(zzM3bConfigOld), "billing/charge.go": []byte(chargeOld)}
			target := tree{"config/config.go": []byte(c.configNew), "billing/charge.go": []byte(c.chargeNew)}
			d, err := Build(build(t, gounits.Split(synth(t, "base1", base, target))), nil, Options{Task: task})
			if err != nil {
				t.Fatal(err)
			}
			if err := d.Covered(); err != nil {
				t.Fatalf("not proved: %v", err)
			}
			it := find(t, d, "billing/charge.go", "cents * 100")
			if it.Task == nil || !it.Task.Outside || !hasSignal(it, SignalOutsideTask) || it.Lane != Decisions {
				t.Errorf("billing/charge.go changes what is charged and the task is about config.go (%s): task %+v, lane %v, reasons %v; want %q",
					c.why, it.Task, it.Lane, it.Reasons, SignalOutsideTask)
			}
		})
	}
}
