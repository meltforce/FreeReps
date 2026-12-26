package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/claude/freereps/internal/storage"
)

// maxNutritionDays bounds the response, which holds an entry for every day of
// the range whether or not it has data.
const maxNutritionDays = 366

// nutritionRange reads start, end and tz. tz is required: a default would
// return day totals that are wrong around midnight and look right.
func nutritionRange(q url.Values) (start, end time.Time, tz string, err error) {
	tz = q.Get("tz")
	// LoadLocation takes "" and "Local" for the zone of the server.
	if tz == "" || tz == "Local" {
		return start, end, "", errors.New("tz must be an IANA time zone name")
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return start, end, "", errors.New("tz must be an IANA time zone name")
	}
	if start, err = time.Parse(time.DateOnly, q.Get("start")); err != nil {
		return start, end, "", errors.New("start must be a date as YYYY-MM-DD")
	}
	if end, err = time.Parse(time.DateOnly, q.Get("end")); err != nil {
		return start, end, "", errors.New("end must be a date as YYYY-MM-DD")
	}
	if end.Before(start) || !end.Before(start.AddDate(0, 0, maxNutritionDays)) {
		return start, end, "", fmt.Errorf("the range must cover 1 to %d days", maxNutritionDays)
	}
	return start, end, tz, nil
}

// handleNutrition returns calories and macronutrients per local calendar day.
func (s *Server) handleNutrition(w http.ResponseWriter, r *http.Request) {
	uid, ok := mustUserID(w, r)
	if !ok {
		return
	}
	start, end, tz, err := nutritionRange(r.URL.Query())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	days, err := s.db.GetNutritionDays(r.Context(), uid, start, end, tz)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"days": days})
}

// handleNutritionPage reports whether the dashboard lists the nutrition page.
func (s *Server) handleNutritionPage(w http.ResponseWriter, r *http.Request) {
	uid, ok := mustUserID(w, r)
	if !ok {
		return
	}
	visible := true
	if _, err := s.db.GetPreference(r.Context(), uid, storage.PrefNutritionPage, &visible); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"visible": visible})
}

// handleSaveNutritionPage stores whether the dashboard lists the nutrition page.
func (s *Server) handleSaveNutritionPage(w http.ResponseWriter, r *http.Request) {
	uid, ok := mustUserID(w, r)
	if !ok {
		return
	}
	var body struct {
		Visible *bool `json:"visible"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Visible == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "visible must be true or false"})
		return
	}
	if err := s.db.SetPreference(r.Context(), uid, storage.PrefNutritionPage, *body.Visible); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "saved"})
}
