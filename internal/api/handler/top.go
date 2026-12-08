package handler

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/nextmap-io/as-stats/internal/store"
)

// TopAS handles GET /api/v1/top/as
func (h *Handler) TopAS(w http.ResponseWriter, r *http.Request) {
	p := parseQueryParams(r)
	p.ExcludeAS = h.LocalAS

	results, totalBytes, err := h.Store.TopAS(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, Response{
		Data: results,
		Meta: &ResponseMeta{
			From:       p.From,
			To:         p.To,
			TotalBytes: totalBytes,
			Limit:      p.Limit,
			Offset:     p.Offset,
		},
	})
}

// TopCountry handles GET /api/v1/top/country — AS traffic aggregated to the
// country level via as_names.country (AS-level geo). ASes with no country are
// grouped under "Unknown".
func (h *Handler) TopCountry(w http.ResponseWriter, r *http.Request) {
	p := parseQueryParams(r)

	results, totalBytes, err := h.Store.TopCountry(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, Response{
		Data: results,
		Meta: &ResponseMeta{
			From:       p.From,
			To:         p.To,
			TotalBytes: totalBytes,
			Limit:      p.Limit,
			Offset:     p.Offset,
		},
	})
}

// TopASTraffic handles GET /api/v1/top/as/traffic
func (h *Handler) TopASTraffic(w http.ResponseWriter, r *http.Request) {
	p := parseQueryParams(r)
	p.ExcludeAS = h.LocalAS
	if p.Limit == 0 || p.Limit > 50 {
		p.Limit = 50
	}

	results, err := h.Store.TopASTrafficSeries(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, Response{
		Data: results,
		Meta: &ResponseMeta{From: p.From, To: p.To, Limit: p.Limit, StepSeconds: store.ASSeriesStepSeconds(p.From, p.To)},
	})
}

// parseTopASByIPVersionParams reads the query of /top/as/traffic/ip-version:
// the common filters (window, link / links, direction), limit 1–50 (default
// 50, larger values clamped). ip_version is refused: the endpoint returns both
// versions of one ranking, and a filter would silently change that ranking.
func parseTopASByIPVersionParams(r *http.Request) (store.QueryParams, error) {
	q := r.URL.Query()
	if q.Has("ip_version") {
		return store.QueryParams{}, errors.New("ip_version is not supported here: the response holds both IPv4 and IPv6 series of one ranking")
	}
	p := parseQueryParams(r)
	p.Limit = store.MaxTopASTrafficLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return store.QueryParams{}, errors.New("limit must be a positive integer")
		}
		p.Limit = min(n, store.MaxTopASTrafficLimit)
	}
	if !p.To.After(p.From) {
		return store.QueryParams{}, errors.New("to must be after from")
	}
	// One page only, ranked by bytes.
	p.Offset, p.Metric, p.IPVersion = 0, "", 0
	return p, nil
}

// TopASTrafficByIPVersion handles GET /api/v1/top/as/traffic/ip-version: the
// top ASes ranked once on all traffic, each with its per-link series split
// into IPv4 and IPv6. meta.from / meta.to are the complete-bucket window the
// store read (store.ASTrafficWindow), meta.step_seconds its bucket width.
func (h *Handler) TopASTrafficByIPVersion(w http.ResponseWriter, r *http.Request) {
	p, err := parseTopASByIPVersionParams(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	p.ExcludeAS = h.LocalAS

	results, from, to, err := h.Store.TopASTrafficByIPVersion(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, Response{
		Data: results,
		Meta: &ResponseMeta{From: from, To: to, Limit: p.Limit, StepSeconds: store.ASSeriesStepSeconds(p.From, p.To)},
	})
}

// TopIP handles GET /api/v1/top/ip?scope=internal|external
func (h *Handler) TopIP(w http.ResponseWriter, r *http.Request) {
	p := parseQueryParams(r)

	scope := r.URL.Query().Get("scope")
	if scope == "internal" && h.LocalIPFilter != "" {
		p.LocalIPFilter = h.LocalIPFilter
	} else if scope == "external" && h.LocalIPFilter != "" {
		p.LocalIPFilter = "NOT " + h.LocalIPFilter + " AND NOT " + store.PrivateRangeSQL("t.ip_address")
	}

	results, _, err := h.Store.TopIP(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, Response{
		Data: results,
		Meta: &ResponseMeta{
			From:   p.From,
			To:     p.To,
			Limit:  p.Limit,
			Offset: p.Offset,
		},
	})
}

// TopPrefix handles GET /api/v1/top/prefix?scope=internal|external
func (h *Handler) TopPrefix(w http.ResponseWriter, r *http.Request) {
	p := parseQueryParams(r)

	scope := r.URL.Query().Get("scope")
	if scope == "internal" && len(h.LocalPrefixes) > 0 {
		p.LocalPrefixes = h.LocalPrefixes
		p.PrefixScope = "internal"
	} else if scope == "external" && len(h.LocalPrefixes) > 0 {
		p.LocalPrefixes = h.LocalPrefixes
		p.PrefixScope = "external"
	}

	results, _, err := h.Store.TopPrefix(r.Context(), p)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, Response{
		Data: results,
		Meta: &ResponseMeta{
			From:   p.From,
			To:     p.To,
			Limit:  p.Limit,
			Offset: p.Offset,
		},
	})
}
