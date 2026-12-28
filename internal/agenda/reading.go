package agenda

import (
	"context"
	"fmt"
)

func (c *collector) readingPaths(ctx context.Context) error {
	if !c.wants(KindPath) || c.s.d.Paths == nil {
		return nil
	}
	list, more, err := c.s.d.Paths.Unfinished(ctx, c.u)
	c.list.Partial = c.list.Partial || more
	for _, p := range list {
		p.Steps = nil
		c.add(Entry{Kind: KindPath, ID: p.ID, Title: p.Title, Detail: fmt.Sprintf("%d/%d", p.Done, p.Total), Day: p.Due, Path: p.Path(), Mine: true, Reading: &p})
	}
	return err
}
