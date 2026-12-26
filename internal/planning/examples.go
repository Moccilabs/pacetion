package planning

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Moccilabs/pacetion/internal/platform/authz"
	"github.com/Moccilabs/pacetion/internal/platform/httpapi"
)

// AddCycle plans a cycle for a demo, by the same rules as anyone who does this by hand, and returns
// its ID.
func (s *Service) AddCycle(ctx context.Context, actor authz.Actor, projectID uuid.UUID, name, description string, startsOn, endsOn time.Time, leadID uuid.UUID) (uuid.UUID, error) {
	c, err := s.create(ctx, actor, projectID.String(), fields{
		Name: &name, Description: &description, StartsOn: httpapi.NewDate(&startsOn), EndsOn: httpapi.NewDate(&endsOn),
		Lead: httpapi.Optional[uuid.UUID]{Sent: true, Value: &leadID},
	})
	return c.ID, err
}
