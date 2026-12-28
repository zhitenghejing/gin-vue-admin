package sitecontrol

import (
	"fmt"
	"time"
)

// The same national schedule drives the queue, rehearsal and annual view.
// Holidays include adjacent rest days listed in the official announcements.
type onCallCalendar struct {
	Source   string            `json:"source"`
	Holidays map[string]string `json:"holidays"`
	Workdays map[string]bool   `json:"workdays"`
}

type holidaySpan struct {
	name               string
	month, first, last int
}

func nationalYear(year int, source string, holidays []holidaySpan, workdays ...string) onCallCalendar {
	c := onCallCalendar{Source: source, Holidays: map[string]string{}, Workdays: map[string]bool{}}
	for _, span := range holidays {
		for day := span.first; day <= span.last; day++ {
			date := time.Date(year, time.Month(span.month), day, 0, 0, 0, 0, beijing)
			c.Holidays[date.Format(time.DateOnly)] = span.name
		}
	}
	for _, date := range workdays {
		c.Workdays[fmt.Sprintf("%d-%s", year, date)] = true
	}
	return c
}

var onCallCalendars = map[int]onCallCalendar{
	2026: nationalYear(2026, "https://www.beijing.gov.cn/cs/gncs/zcwj/202603/t20260327_4568275.html", []holidaySpan{
		{"元旦", 1, 1, 3}, {"春节", 2, 15, 23}, {"清明节", 4, 4, 6}, {"劳动节", 5, 1, 5}, {"端午节", 6, 19, 21}, {"中秋节", 9, 25, 27}, {"国庆节", 10, 1, 7},
	}, "01-04", "02-14", "02-28", "05-09", "09-20", "10-10"),
	2027: nationalYear(2027, "https://chinajob.mohrss.gov.cn/h5/c/2026-11-09/635850.shtml", []holidaySpan{
		{"元旦", 1, 1, 3}, {"春节", 2, 5, 13}, {"清明节", 4, 3, 5}, {"劳动节", 5, 1, 5}, {"端午节", 6, 9, 9}, {"中秋节", 9, 15, 15}, {"国庆节", 10, 1, 7},
	}, "01-31", "02-14", "05-08", "09-26", "10-09"),
}
