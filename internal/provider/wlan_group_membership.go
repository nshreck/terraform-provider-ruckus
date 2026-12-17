package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// SmartZone does not take a group in the WLAN payload: membership is managed
// through /rkszones/{zone}/wlangroups/{group}/members, and every new WLAN starts
// in the zone's "default" group.

const defaultWLANGroupName = "default"

func (c *APIClient) wlanGroupsURL(zoneID, suffix string) string {
	q := url.Values{}
	q.Set("serviceTicket", c.ServiceTicket)
	return fmt.Sprintf("%s/wsg/api/public/%s/rkszones/%s/wlangroups%s?%s",
		c.BaseURL, c.APIVersion, url.PathEscape(zoneID), suffix, q.Encode())
}

func (c *APIClient) listWLANGroups(ctx context.Context, zoneID string) ([]wlanGroupListItem, error) {
	var out wlanGroupListResp
	if err := doGET(ctx, c.HTTP, c.wlanGroupsURL(zoneID, ""), &out); err != nil {
		return nil, fmt.Errorf("list WLAN groups: %w", err)
	}
	return out.List, nil
}

func (c *APIClient) addWLANToGroup(ctx context.Context, zoneID, groupID, wlanID string) error {
	body, _ := json.Marshal(addWLANToGroupReq{ID: wlanID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.wlanGroupsURL(zoneID, "/"+url.PathEscape(groupID)+"/members"), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	if err := doJSON(ctx, c.HTTP, req, nil); err != nil {
		return fmt.Errorf("add WLAN %s to group %s: %w", wlanID, groupID, err)
	}
	return nil
}

func (c *APIClient) removeWLANFromGroup(ctx context.Context, zoneID, groupID, wlanID string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete,
		c.wlanGroupsURL(zoneID, "/"+url.PathEscape(groupID)+"/members/"+url.PathEscape(wlanID)), nil)
	if err != nil {
		return err
	}
	if err := doJSON(ctx, c.HTTP, req, nil); err != nil {
		return fmt.Errorf("remove WLAN %s from group %s: %w", wlanID, groupID, err)
	}
	return nil
}

func hasMember(g wlanGroupListItem, wlanID string) bool {
	return slices.ContainsFunc(g.Members, func(m wlanGroupMember) bool { return m.ID == wlanID })
}

// placeWLANInGroup moves a WLAN into target, out of fromGroupID (or, when that
// is empty, out of the default group). When target is null or unknown the WLAN
// is left where it is. It returns the group the WLAN ends up reported in.
func (c *APIClient) placeWLANInGroup(ctx context.Context, zoneID, wlanID, fromGroupID string, target types.String) (types.String, error) {
	groups, err := c.listWLANGroups(ctx, zoneID)
	if err != nil {
		return types.StringNull(), err
	}
	if target.IsNull() || target.IsUnknown() {
		return groupIDFor(groups, wlanID, fromGroupID), nil
	}
	targetID := target.ValueString()

	idx := slices.IndexFunc(groups, func(g wlanGroupListItem) bool { return g.ID == targetID })
	if idx < 0 {
		return types.StringNull(), fmt.Errorf("WLAN group %s not found in zone %s", targetID, zoneID)
	}
	if !hasMember(groups[idx], wlanID) {
		if err := c.addWLANToGroup(ctx, zoneID, targetID, wlanID); err != nil {
			return types.StringNull(), err
		}
	}

	for _, g := range groups {
		leave := g.ID != targetID && hasMember(g, wlanID) &&
			(g.ID == fromGroupID || (fromGroupID == "" && g.Name == defaultWLANGroupName))
		if leave {
			if err := c.removeWLANFromGroup(ctx, zoneID, g.ID, wlanID); err != nil {
				return types.StringNull(), err
			}
		}
	}
	return types.StringValue(targetID), nil
}

// currentGroupID reports which group a WLAN is in. apiGroupID is the groupId of
// the WLAN itself, used when the controller supplies one; otherwise group
// membership is looked up, preferring the group already in state.
func (c *APIClient) currentGroupID(ctx context.Context, zoneID, wlanID, apiGroupID, stateGroupID string) (types.String, error) {
	if apiGroupID != "" {
		return types.StringValue(apiGroupID), nil
	}
	groups, err := c.listWLANGroups(ctx, zoneID)
	if err != nil {
		return types.StringNull(), err
	}
	return groupIDFor(groups, wlanID, stateGroupID), nil
}

// groupIDFor picks the group to report for a WLAN, which may be in several:
// preferred if it holds the WLAN, else the first non-default group, else default.
func groupIDFor(groups []wlanGroupListItem, wlanID, preferred string) types.String {
	var fallback string
	for _, g := range groups {
		if !hasMember(g, wlanID) {
			continue
		}
		if g.ID == preferred {
			return types.StringValue(g.ID)
		}
		if fallback == "" || (g.Name != defaultWLANGroupName && groupName(groups, fallback) == defaultWLANGroupName) {
			fallback = g.ID
		}
	}
	if fallback == "" {
		return types.StringNull()
	}
	return types.StringValue(fallback)
}

func groupName(groups []wlanGroupListItem, id string) string {
	for _, g := range groups {
		if g.ID == id {
			return g.Name
		}
	}
	return ""
}
