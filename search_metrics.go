package main

import (
	"strconv"
	"time"
)

const (
	catalogDateLayout = "2006/01/02 15:04 -07:00"
	detailDateLayout  = "2006-01-02 15:04 -0700"
)

func (item *card) setSearchMetrics(posted, commented string, likes, mylists *int) {
	item.sortMetrics = nil
	date, detail := postingDates(posted)
	item.details.posted = detail
	last := catalogDateTime(commented)
	if date == "" && last == "" && (likes == nil || *likes < 0) && (mylists == nil || *mylists < 0) {
		return
	}
	out := make(map[string]string, 4)
	if date != "" {
		out["f"] = date
	}
	if last != "" {
		out["n"] = last
	}
	if likes != nil && *likes >= 0 {
		out["likeCount"] = strconv.Itoa(*likes)
	}
	if mylists != nil && *mylists >= 0 {
		out["m"] = strconv.Itoa(*mylists)
	}
	item.sortMetrics = out
}

// The details and sort labels use different display formats for one timestamp.
func postingDates(raw string) (catalog, detail string) {
	if raw != "" {
		if at, err := time.Parse(time.RFC3339, raw); err == nil {
			return at.Format(catalogDateLayout), at.Format(detailDateLayout)
		}
	}
	return "", ""
}

func catalogDateTime(raw string) string {
	if raw == "" {
		return ""
	}
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return ""
	}
	return at.Format(catalogDateLayout)
}

func (item card) searchMetric(r screenRoute) string {
	if len(item.sortMetrics) == 0 {
		return ""
	}
	sort, _ := r.searchSort()
	if value := item.sortMetrics[sort.urlKey]; value != "" {
		return sort.label + "：" + value
	}
	return ""
}
