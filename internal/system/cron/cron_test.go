package cron

import (
	"encoding/json"
	"testing"
)

// The Schedule preset picker in the UI reads `label` and `value`. When these
// were served from a tag-less anonymous struct they marshalled as `Label` and
// `Value`, so every option rendered as an identical "()".
func TestCommonSchedulesJSONKeys(t *testing.T) {
	presets := CommonSchedules()
	if len(presets) == 0 {
		t.Fatal("CommonSchedules returned no presets")
	}

	data, err := json.Marshal(presets)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var decoded []map[string]string
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	for i, got := range decoded {
		if len(got) != 2 {
			t.Errorf("preset %d: got keys %v, want exactly label and value", i, got)
		}
		if got["label"] == "" {
			t.Errorf("preset %d: empty or missing %q key (raw: %v)", i, "label", got)
		}
		if got["value"] == "" {
			t.Errorf("preset %d: empty or missing %q key (raw: %v)", i, "value", got)
		}
	}
}

// Every preset must be a schedule the validator accepts — otherwise picking
// one from the dropdown produces a job the API then rejects.
func TestCommonSchedulesAreValid(t *testing.T) {
	for _, p := range CommonSchedules() {
		if err := ValidateSchedule(p.Value); err != nil {
			t.Errorf("preset %q (%q) fails validation: %v", p.Label, p.Value, err)
		}
	}
}
