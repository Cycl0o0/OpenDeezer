package deezer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer/pipe"
)

func TestRecommendationFeedback(t *testing.T) {
	for _, ban := range []bool{false, true} {
		opName, field := "BanTrackFromRecommendation", "banTrackFromRecommendation"
		if !ban {
			opName, field = "UnbanTrackFromRecommendation", "unbanTrackFromRecommendation"
		}
		for _, fixture := range []struct {
			id   string
			flag any
			ok   bool
		}{{"31", ban, true}, {"32", ban, false}, {"31", !ban, false}, {"31", nil, false}} {
			calls := 0
			c, _ := fakePlaylistEditor(t, func(op pipe.Request) string {
				calls++
				if op.OperationName != opName || len(op.Variables) != 1 || op.Variables["trackId"] != "31" || !strings.Contains(op.Query, field+"(trackId: $trackId)") {
					t.Fatal(op)
				}
				payload, _ := json.Marshal(map[string]any{"id": fixture.id, "isBannedFromRecommendation": fixture.flag})
				return fmt.Sprintf(`{"data":{"%s":{"track":%s}}}`, field, payload)
			})
			f := c.NewFlowSession()
			if err := f.SetTrackBanned(t.Context(), "31", ban); (err == nil) != fixture.ok || calls != 1 {
				t.Fatal(fixture, err, calls)
			}
			if f.SetTrackBanned(t.Context(), "0", ban) == nil || calls != 1 {
				t.Fatal("invalid id sent")
			}
		}
	}
}

func configPage(id, cursor string, more, edited bool) string {
	return fmt.Sprintf(`{"data":{"flowConfig":{"id":"mix","clusterConfigurations":{"pageInfo":{"hasNextPage":%t,"endCursor":%q},"edges":[{"node":{"id":"row-%s","isEnabled":false,"isEditedByUser":%t,"cluster":{"id":%q,"title":"Mix group"}}}]}}}}`, more, cursor, id, edited, id)
}

const customMix = `{"data":{"flowConfig":{"id":"mix","hasCustomizableClusterConfigurations":true}}}`

func TestFlowSettingsPages(t *testing.T) {
	calls := 0
	c, _ := fakePlaylistEditor(t, func(op pipe.Request) string {
		calls++
		if op.Variables["flowConfigId"] != "mix" {
			t.Fatal(op)
		}
		if calls == 1 && op.OperationName == "CustomizableFlowConfig" {
			return customMix
		}
		if op.OperationName != "FlowConfig" {
			t.Fatal(op)
		}
		v := op.Variables
		switch calls {
		case 2:
			if v["filter"] != "CONSIDERED" || v["first"] != float64(50) || v["cursor"] != nil {
				t.Fatal(v)
			}
			return configPage("a", "opaque:3", true, false)
		case 3:
			if v["filter"] != "CONSIDERED" || v["cursor"] != "opaque:3" {
				t.Fatal(v)
			}
			return configPage("b", "", false, true)
		case 4:
			if v["filter"] != "NOT_CONSIDERED" || v["first"] != float64(10) || v["cursor"] != nil {
				t.Fatal(v)
			}
			return configPage("c", "", false, false)
		}
		t.Fatal("unexpected page")
		return ""
	})
	tuner := FlowTuner{source: c.NewFlowSession(), id: "mix", ID: "overwritten"}
	settings, err := tuner.Settings(t.Context())
	if err != nil || !settings.Customizable || len(settings.Considered) != 2 || len(settings.Excluded) != 1 || settings.Considered[0].ID != "a" || !settings.Considered[1].Edited || settings.Excluded[0].ID != "c" || calls != 4 {
		t.Fatal(settings, err, calls)
	}
}

func TestFlowIncompletePages(t *testing.T) {
	for _, bad := range []string{
		configPage("a", "", true, false),
		configPage("a", "same", true, false),
		strings.Replace(configPage("a", "", false, false), `"isEnabled":false`, `"unrelated":false`, 1),
		strings.Replace(configPage("a", "", false, false), `"mix"`, `"wrong"`, 1),
		strings.Replace(configPage("a", "", false, false), `"hasNextPage":false`, `"unrelated":false`, 1),
		`{"data":{"flowConfig":{"id":"mix","clusterConfigurations":{"edges":null,"pageInfo":{"hasNextPage":false}}}}}`,
	} {
		calls := 0
		c, _ := fakePlaylistEditor(t, func(op pipe.Request) string {
			calls++
			if calls == 1 {
				return customMix
			}
			if calls > 3 {
				t.Fatal("unbounded requests")
			}
			if calls == 3 {
				return configPage("b", "same", true, false)
			}
			return bad
		})
		mix := FlowTuner{source: c.NewFlowSession(), id: "mix"}
		got, err := mix.Settings(t.Context())
		if !errors.Is(err, ErrFlowIncomplete) || got.Customizable || len(got.Considered) > 0 {
			t.Fatal(got, err)
		}
	}
}

func TestFlowResetChecksBothGroups(t *testing.T) {
	for _, fixture := range []struct {
		reply      string
		edited, ok bool
		reads      int
	}{
		{`{"__typename":"SyntheticReceipt"}`, false, true, 3},
		{`{"__typename":"SyntheticReceipt"}`, true, false, 3},
		{`{"__typename":"ResetFlowConfigClustersError","isInvalidFlowConfigId":false}`, false, false, 0},
		{`{"__typename":"ResetFlowConfigClustersError"}`, false, false, 0},
		{`{}`, false, false, 0},
	} {
		writes, reads := 0, 0
		c, _ := fakePlaylistEditor(t, func(op pipe.Request) string {
			if op.Variables["flowConfigId"] != "mix" {
				t.Fatal(op)
			}
			if op.OperationName == "ResetFlowConfig" {
				writes++
				return `{"data":{"resetFlowConfigClusters":` + fixture.reply + `}}`
			}
			reads++
			if op.OperationName == "CustomizableFlowConfig" {
				return customMix
			}
			if op.Variables["filter"] == "CONSIDERED" {
				return configPage("a", "", false, false)
			}
			return configPage("b", "", false, fixture.edited)
		})
		tuner := FlowTuner{source: c.NewFlowSession(), id: "mix"}
		err := tuner.Reset(t.Context())
		if (err == nil) != fixture.ok || writes != 1 || reads != fixture.reads {
			t.Fatal(err, writes, reads)
		}
	}
}

func TestFlowPreferencesListener(t *testing.T) {
	c, _ := fakePlaylistEditor(t, func(op pipe.Request) string {
		if op.OperationName != "CustomizableFlowConfig" {
			t.Fatal("unexpected operation", op.OperationName)
		}
		return strings.Replace(customMix, ":true", ":false", 1)
	})
	f := c.NewFlowSession()
	mix := FlowTuner{source: f, id: "mix"}
	if settings, err := mix.Settings(t.Context()); err != nil || settings.Customizable {
		t.Fatal(settings, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := f.SetTrackBanned(ctx, "31", true); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.userID = "43"
	c.mu.Unlock()
	if _, err := mix.Settings(t.Context()); err == nil {
		t.Fatal("read after switch")
	}
	if mix.Reset(t.Context()) == nil || f.SetTrackBanned(t.Context(), "31", false) == nil {
		t.Fatal("write after switch")
	}
}
