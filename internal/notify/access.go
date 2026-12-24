package notify

import (
	"context"
	"strconv"
)

// KindAccessRequest tells an owner that a member asks to view their page; its Ref is "x" and the request id.
const KindAccessRequest = "access_request"

// AccessRequest stores a note for the page's owner in the asker's name, even when the owner muted the page.
func (s *Service) AccessRequest(ctx context.Context, pageID string, ownerID, askerID, request int64) error {
	return s.insert(ctx, []Note{{UserID: ownerID, ActorID: askerID, Kind: KindAccessRequest, PageID: pageID, Ref: "x" + strconv.FormatInt(request, 10)}})
}
