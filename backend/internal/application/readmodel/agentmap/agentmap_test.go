package agentmap

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/brushknight/agents-deck/backend/internal/application/ports/in/queries/mapget"
	"github.com/brushknight/agents-deck/backend/internal/domain/access"
	"github.com/brushknight/agents-deck/backend/internal/domain/agentmap"
	"github.com/brushknight/agents-deck/backend/internal/domain/links"
	"github.com/brushknight/agents-deck/backend/internal/domain/model"
	"github.com/brushknight/agents-deck/backend/internal/domain/traffic"
)

// The map is the agents its caller sees, the links between two of them,
// their spots (shown, never saved) and the traffic.
func TestMap(t *testing.T) {
	saved := 0
	spots := agentmap.New(func([]byte) error { saved++; return nil })
	told := 0
	spots.OnChange(func() { told++ })
	at := time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)
	m := New(func() Sources {
		return Sources{
			Agents: func(by access.Caller) []model.Agent {
				if by.Name == "giver" {
					return []model.Agent{{ID: "a1"}}
				}
				return []model.Agent{{ID: "a1"}, {ID: "a2", Project: &model.Project{Name: "Garden"}}}
			},
			Links: func() []links.Pair { return []links.Pair{{"a1", "a2"}} },
			Spots: spots,
			Pairs: func() []traffic.Pair { return []traffic.Pair{{From: "web", To: "a1", Count1h: 1, Last: at}} },
		}
	})
	all, err := m.Get(context.Background(), mapget.MapGetQuery{Caller: access.Caller{Kind: access.KindWeb}})
	if err != nil || len(all.Nodes) != 2 || fmt.Sprint(all.Lines) != "[[a1 a2]]" || len(all.Traffic) != 1 {
		t.Fatalf("map: %+v %v", all, err)
	}
	if all.Nodes[0] == all.Nodes[1] {
		t.Errorf("two tiles on one spot: %+v", all.Nodes)
	}
	if saved != 0 || told != 0 || len(spots.Spots()) != 0 {
		t.Errorf("a read saved %d, told %d, kept %v", saved, told, spots.Spots())
	}
	some := m.Map(access.Caller{Kind: access.KindDevice, Name: "giver"})
	if len(some.Nodes) != 1 || len(some.Lines) != 0 {
		t.Errorf("the giver's map: %+v", some)
	}
	// No spots and no other source: every tile at 0, 0, empty lists.
	bare := New(func() Sources {
		return Sources{Agents: func(access.Caller) []model.Agent { return []model.Agent{{ID: "a1"}} }}
	}).Map(access.Caller{})
	if len(bare.Nodes) != 1 || bare.Nodes[0].X != 0 || bare.Lines == nil || bare.Traffic == nil || bare.Zoom != 1 {
		t.Errorf("bare: %+v", bare)
	}
}
