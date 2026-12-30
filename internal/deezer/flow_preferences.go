package deezer

import (
	"context"
	"errors"
	"strings"
	"unicode"

	"github.com/Cycl0o0/OpenDeezer/v4/internal/deezer/pipe"
)

var (
	ErrFlowIncomplete  = errors.New("incomplete Flow configuration")
	ErrFlowUnconfirmed = errors.New("Flow change not confirmed")
)

func (f *FlowSession) listener() (session, error) {
	if !f.Current() {
		return session{}, errListenerChanged
	}
	s := f.client.current()
	if s.rootID != f.root || s.userID != f.profile {
		return session{}, errListenerChanged
	}
	return s, nil
}

// SetTrackBanned changes recommendation eligibility, independently of favorites
// and the playback queue. Acknowledgement must match both the track and the flag.
func (f *FlowSession) SetTrackBanned(ctx context.Context, id string, banned bool) error {
	if !libraryID(id) {
		return errors.New("invalid track ID")
	}
	s, err := f.listener()
	if err != nil {
		return err
	}
	op := pipe.Request{OperationName: "BanTrackFromRecommendation", Query: banFlowQuery, Variables: map[string]any{"trackId": id}}
	if !banned {
		op.OperationName = "UnbanTrackFromRecommendation"
		op.Query = unbanFlowQuery
	}
	type result struct {
		Track struct {
			ID                         string
			IsBannedFromRecommendation *bool
		}
	}
	var data struct{ BanTrackFromRecommendation, UnbanTrackFromRecommendation result }
	if err := f.client.graphAttempt(ctx, s, op, &data); err != nil {
		return err
	}
	if !f.Current() {
		return errListenerChanged
	}
	track := data.BanTrackFromRecommendation.Track
	if !banned {
		track = data.UnbanTrackFromRecommendation.Track
	}
	flag := track.IsBannedFromRecommendation
	if track.ID != id || flag == nil || *flag != banned {
		return ErrFlowUnconfirmed
	}
	return nil
}

// FlowCluster describes a group of similar music. Its ID is not a radio tuner.
type FlowCluster struct {
	ID, Title       string
	Enabled, Edited bool
}

// FlowSettings is a complete snapshot of the advertised mix. A read-only
// mix has no editable clusters.
type FlowSettings struct {
	Customizable         bool
	Considered, Excluded []FlowCluster
}

// Settings reads both sections and rejects incomplete or looping pages.
func (t FlowTuner) Settings(ctx context.Context) (FlowSettings, error) {
	s, err := t.source.listener()
	if err != nil || t.id == "" {
		return FlowSettings{}, errListenerChanged
	}
	c := t.source.client
	var data struct {
		FlowConfig struct {
			ID                                   string
			HasCustomizableClusterConfigurations *bool
		}
	}
	op := pipe.Request{OperationName: "CustomizableFlowConfig", Query: customFlowQuery, Variables: map[string]any{"flowConfigId": t.id}}
	if err := c.graphFor(ctx, s, op, &data); err != nil {
		return FlowSettings{}, err
	}
	cfg := data.FlowConfig
	if cfg.ID != t.id || cfg.HasCustomizableClusterConfigurations == nil {
		return FlowSettings{}, ErrFlowIncomplete
	}
	var out FlowSettings
	out.Customizable = *cfg.HasCustomizableClusterConfigurations
	if out.Customizable {
		seen := make(map[string]bool)
		out.Considered, err = t.clusters(ctx, s, "CONSIDERED", 50, seen)
		if err != nil {
			return FlowSettings{}, err
		}
		out.Excluded, err = t.clusters(ctx, s, "NOT_CONSIDERED", 10, seen)
		if err != nil {
			return FlowSettings{}, err
		}
	}
	if !t.source.Current() {
		return FlowSettings{}, errListenerChanged
	}
	return out, nil
}

type flowPage struct {
	FlowConfig struct {
		ID                    string
		ClusterConfigurations struct {
			PageInfo struct {
				EndCursor   string
				HasNextPage *bool
			}
			Edges []struct {
				Node struct {
					ID                        string
					IsEnabled, IsEditedByUser *bool
					Cluster                   struct{ ID, Title string }
				}
			}
		}
	}
}

func (t FlowTuner) clusters(ctx context.Context, s session, filter string, size int, seen map[string]bool) ([]FlowCluster, error) {
	var rows []FlowCluster
	var cursor any
	cursors := make(map[string]bool)
	for page := 0; page < 100; page++ {
		var data flowPage
		op := pipe.Request{OperationName: "FlowConfig", Query: flowClustersQuery, Variables: map[string]any{
			"flowConfigId": t.id, "filter": filter, "first": size, "cursor": cursor,
		}}
		if err := t.source.client.graphFor(ctx, s, op, &data); err != nil {
			return nil, err
		}
		conn := data.FlowConfig.ClusterConfigurations
		more := conn.PageInfo.HasNextPage
		if data.FlowConfig.ID != t.id || more == nil || conn.Edges == nil || len(conn.Edges) > size {
			return nil, ErrFlowIncomplete
		}
		for _, edge := range conn.Edges {
			n := edge.Node
			title := strings.TrimSpace(n.Cluster.Title)
			id := n.Cluster.ID
			if n.ID == "" || id == "" || seen[id] || n.IsEnabled == nil || n.IsEditedByUser == nil || title == "" || strings.IndexFunc(title, unicode.IsControl) >= 0 {
				return nil, ErrFlowIncomplete
			}
			seen[id] = true
			rows = append(rows, FlowCluster{ID: id, Title: title, Enabled: *n.IsEnabled, Edited: *n.IsEditedByUser})
		}
		if !*more {
			return rows, nil
		}
		next := conn.PageInfo.EndCursor
		if len(conn.Edges) == 0 || strings.TrimSpace(next) == "" || cursors[next] {
			return nil, ErrFlowIncomplete
		}
		cursors[next] = true
		cursor = next
	}
	return nil, ErrFlowIncomplete
}

// Reset clears custom music groups for this mix. The captured success
// discriminator is redacted. Verify the resulting settings without replay.
func (t FlowTuner) Reset(ctx context.Context) error {
	s, err := t.source.listener()
	if err != nil || t.id == "" {
		return errListenerChanged
	}
	var data struct {
		ResetFlowConfigClusters struct {
			Type    string `json:"__typename"`
			Invalid *bool  `json:"isInvalidFlowConfigId"`
		}
	}
	op := pipe.Request{OperationName: "ResetFlowConfig", Query: resetFlowQuery, Variables: map[string]any{"flowConfigId": t.id}}
	if err := t.source.client.graphAttempt(ctx, s, op, &data); err != nil {
		return err
	}
	result := data.ResetFlowConfigClusters
	if result.Type == "" || result.Invalid != nil || strings.HasSuffix(result.Type, "Error") {
		return ErrFlowUnconfirmed
	}
	after, err := t.Settings(ctx)
	if err != nil || !after.Customizable {
		return ErrFlowUnconfirmed
	}
	for _, group := range [][]FlowCluster{after.Considered, after.Excluded} {
		for _, cluster := range group {
			if cluster.Edited {
				return ErrFlowUnconfirmed
			}
		}
	}
	return nil
}

const banFlowQuery = `mutation BanTrackFromRecommendation($trackId: String!) {
  banTrackFromRecommendation(trackId: $trackId) {
    track {
      id
      isBannedFromRecommendation
      __typename
    }
    __typename
  }
}`

const unbanFlowQuery = `mutation UnbanTrackFromRecommendation($trackId: String!) {
  unbanTrackFromRecommendation(trackId: $trackId) {
    track {
      id
      isBannedFromRecommendation
      __typename
    }
    __typename
  }
}`

const customFlowQuery = `query CustomizableFlowConfig($flowConfigId: String!) {
  flowConfig(flowConfigId: $flowConfigId) {
    id
    hasCustomizableClusterConfigurations
    __typename
  }
}`

const flowClustersQuery = `query FlowConfig($flowConfigId: String!, $filter: FlowConfigClusterFilter = ALL, $first: Int!, $cursor: String) {
  flowConfig(flowConfigId: $flowConfigId) {
    id
    title
    clusterConfigurations(filter: $filter, after: $cursor, first: $first) {
      pageInfo {
        endCursor
        hasNextPage
        __typename
      }
      edges {
        node {
          ...FlowConfigClusterConfiguration
          __typename
        }
        __typename
      }
      __typename
    }
    __typename
  }
}

fragment FlowConfigClusterConfiguration on FlowConfigClusterConfiguration {
  id
  isEnabled
  isEditedByUser
  cluster {
    id
    title
  }
}`

const resetFlowQuery = `mutation ResetFlowConfig($flowConfigId: String!) {
  resetFlowConfigClusters(input: {flowConfigId: $flowConfigId}) {
    ... on ResetFlowConfigClustersError {
      isInvalidFlowConfigId
      __typename
    }
    __typename
  }
}`
