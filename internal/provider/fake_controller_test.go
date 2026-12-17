package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
)

const (
	fakeUser     = "admin"
	fakePassword = "hunter2"
	fakeTicket   = "ST-fake-ticket"
	fakeZoneID   = "zone-1"
	fakeZoneName = "HQ"
	fakeDefault  = "group-default"
)

// fakeController is an in-memory stand-in for the parts of the SmartZone public
// API the provider uses. It models the behavior the provider relies on; it does
// not prove that a real controller accepts the same payloads.
type fakeController struct {
	*httptest.Server

	mu       sync.Mutex
	nextID   map[string]int
	wlans    map[string]map[string]any
	groups   map[string]*wlanGroupListItem
	requests []string                  // "METHOD /path" after the API version prefix
	bodies   map[string]map[string]any // last JSON body per "METHOD /path"
	failures map[string]int            // "METHOD /path" -> status to return
}

func newFakeController(t *testing.T) *fakeController {
	t.Helper()
	f := &fakeController{
		nextID: map[string]int{},
		wlans:  map[string]map[string]any{},
		groups: map[string]*wlanGroupListItem{
			fakeDefault: {ID: fakeDefault, Name: "default"},
		},
		bodies:   map[string]map[string]any{},
		failures: map[string]int{},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /serviceTicket", f.login)
	mux.HandleFunc("GET /rkszones", func(w http.ResponseWriter, _ *http.Request) {
		// The decoy ensures the provider matches on the exact name.
		writeJSON(w, http.StatusOK, zonesResp{List: []zone{
			{ID: "zone-decoy", Name: fakeZoneName + "-annex"},
			{ID: fakeZoneID, Name: fakeZoneName},
		}})
	})

	const wlans = "/rkszones/" + fakeZoneID + "/wlans"
	mux.HandleFunc("GET "+wlans, f.listWLANs)
	mux.HandleFunc("POST "+wlans, f.createWLAN)
	mux.HandleFunc("GET "+wlans+"/{id}", f.getWLAN)
	mux.HandleFunc("PUT "+wlans+"/{id}", f.updateWLAN)
	mux.HandleFunc("DELETE "+wlans+"/{id}", f.deleteWLAN)

	const groups = "/rkszones/" + fakeZoneID + "/wlangroups"
	mux.HandleFunc("GET "+groups, f.listGroups)
	mux.HandleFunc("POST "+groups, f.createGroup)
	mux.HandleFunc("GET "+groups+"/{id}", f.getGroup)
	mux.HandleFunc("PUT "+groups+"/{id}", f.updateGroup)
	mux.HandleFunc("DELETE "+groups+"/{id}", f.deleteGroup)
	mux.HandleFunc("POST "+groups+"/{id}/members", f.addMember)
	mux.HandleFunc("DELETE "+groups+"/{id}/members/{wlan}", f.removeMember)

	f.Server = httptest.NewServer(http.StripPrefix("/wsg/api/public/v13_1", f.middleware(mux)))
	t.Cleanup(f.Close)
	return f
}

// middleware serializes requests, records them, injects failures and enforces
// the service ticket on everything except login.
func (f *fakeController) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()

		key := r.Method + " " + r.URL.Path
		f.requests = append(f.requests, key)
		if r.Method == http.MethodPost || r.Method == http.MethodPut {
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"message": err.Error()})
				return
			}
			f.bodies[key] = body
		}
		if status, ok := f.failures[key]; ok {
			// Echo the URL, so tests can check that the ticket is redacted.
			writeJSON(w, status, map[string]string{"message": "injected failure at " + r.URL.String()})
			return
		}
		if r.URL.Path != "/serviceTicket" && r.URL.Query().Get("serviceTicket") != fakeTicket {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// fail makes every later request matching key ("METHOD /path") return status.
func (f *fakeController) fail(key string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failures[key] = status
}

func (f *fakeController) clearFailures() {
	f.mu.Lock()
	defer f.mu.Unlock()
	clear(f.failures)
}

// body returns the last JSON body received for key ("METHOD /path").
func (f *fakeController) body(key string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.bodies[key]
}

// members returns the WLAN IDs in the named group, and whether it exists.
func (f *fakeController) members(groupName string) ([]string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, g := range f.groups {
		if g.Name == groupName {
			ids := []string{}
			for _, m := range g.Members {
				ids = append(ids, m.ID)
			}
			slices.Sort(ids)
			return ids, true
		}
	}
	return nil, false
}

// addWLAN seeds a WLAN as if it had been created outside Terraform.
func (f *fakeController) addWLAN(id string, fields map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fields["id"] = id
	fields["zoneId"] = fakeZoneID
	f.wlans[id] = fields
	f.groups[fakeDefault].Members = append(f.groups[fakeDefault].Members, wlanGroupMember{ID: id})
}

// removeAll deletes every WLAN and non-default group behind Terraform's back.
func (f *fakeController) removeAll() {
	f.mu.Lock()
	defer f.mu.Unlock()
	clear(f.wlans)
	for id := range f.groups {
		if id != fakeDefault {
			delete(f.groups, id)
		}
	}
}

// empty reports whether only the built-in default group is left.
func (f *fakeController) empty() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.wlans) != 0 || len(f.groups) != 1 {
		return fmt.Errorf("controller still has %d WLANs and %d groups", len(f.wlans), len(f.groups))
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// The handlers below run with f.mu held by middleware.

func (f *fakeController) newID(prefix string) string {
	f.nextID[prefix]++
	return fmt.Sprintf("%s-%d", prefix, f.nextID[prefix])
}

func (f *fakeController) login(w http.ResponseWriter, _ *http.Request) {
	b := f.bodies["POST /serviceTicket"]
	if b["username"] != fakeUser || b["password"] != fakePassword {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	writeJSON(w, http.StatusOK, loginResp{ServiceTicket: fakeTicket})
}

func (f *fakeController) listWLANs(w http.ResponseWriter, _ *http.Request) {
	list := []map[string]any{}
	for _, wl := range f.wlans {
		list = append(list, map[string]any{"id": wl["id"], "name": wl["name"], "ssid": wl["ssid"]})
	}
	writeJSON(w, http.StatusOK, map[string]any{"totalCount": len(list), "list": list})
}

func (f *fakeController) createWLAN(w http.ResponseWriter, r *http.Request) {
	wl := f.bodies[r.Method+" "+r.URL.Path]
	id := f.newID("wlan")
	stored := map[string]any{"id": id, "zoneId": fakeZoneID}
	for k, v := range wl {
		stored[k] = v
	}
	f.wlans[id] = stored
	// SmartZone places new WLANs in the zone's default group.
	def := f.groups[fakeDefault]
	def.Members = append(def.Members, wlanGroupMember{ID: id})
	writeJSON(w, http.StatusCreated, wlanID{ID: id})
}

func (f *fakeController) getWLAN(w http.ResponseWriter, r *http.Request) {
	wl, ok := f.wlans[r.PathValue("id")]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, wl)
}

func (f *fakeController) updateWLAN(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := f.wlans[id]; !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	stored := map[string]any{"id": id, "zoneId": fakeZoneID}
	for k, v := range f.bodies[r.Method+" "+r.URL.Path] {
		stored[k] = v
	}
	f.wlans[id] = stored
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakeController) deleteWLAN(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := f.wlans[id]; !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	delete(f.wlans, id)
	for _, g := range f.groups {
		g.Members = slices.DeleteFunc(g.Members, func(m wlanGroupMember) bool { return m.ID == id })
	}
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakeController) listGroups(w http.ResponseWriter, _ *http.Request) {
	var list wlanGroupListResp
	for _, g := range f.groups {
		list.List = append(list.List, *g)
	}
	writeJSON(w, http.StatusOK, list)
}

func (f *fakeController) createGroup(w http.ResponseWriter, r *http.Request) {
	b := f.bodies[r.Method+" "+r.URL.Path]
	g := &wlanGroupListItem{ID: f.newID("group")}
	g.Name, _ = b["name"].(string)
	g.Description, _ = b["description"].(string)
	f.groups[g.ID] = g
	writeJSON(w, http.StatusCreated, createWLANGroupResp{ID: g.ID})
}

func (f *fakeController) getGroup(w http.ResponseWriter, r *http.Request) {
	g, ok := f.groups[r.PathValue("id")]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (f *fakeController) updateGroup(w http.ResponseWriter, r *http.Request) {
	g, ok := f.groups[r.PathValue("id")]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	b := f.bodies[r.Method+" "+r.URL.Path]
	g.Name, _ = b["name"].(string)
	g.Description, _ = b["description"].(string)
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakeController) deleteGroup(w http.ResponseWriter, r *http.Request) {
	if _, ok := f.groups[r.PathValue("id")]; !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	delete(f.groups, r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

func (f *fakeController) addMember(w http.ResponseWriter, r *http.Request) {
	g, ok := f.groups[r.PathValue("id")]
	id, _ := f.bodies[r.Method+" "+r.URL.Path]["id"].(string)
	if _, exists := f.wlans[id]; !ok || !exists {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	g.Members = append(g.Members, wlanGroupMember{ID: id})
	w.WriteHeader(http.StatusCreated)
}

func (f *fakeController) removeMember(w http.ResponseWriter, r *http.Request) {
	g, ok := f.groups[r.PathValue("id")]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	before := len(g.Members)
	g.Members = slices.DeleteFunc(g.Members, func(m wlanGroupMember) bool { return m.ID == r.PathValue("wlan") })
	if len(g.Members) == before {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
