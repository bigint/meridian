package agent

import "time"

const dropMinutes = 60

type bucket struct {
	Minute int64
	Rows   int64
}

// drops counts rows dropped in each of the last 60 minutes.
type drops struct {
	Buckets [dropMinutes]bucket
}

func (d *drops) Count(rows int64) {
	if rows <= 0 {
		return
	}
	minute := nowMinute()
	slot := &d.Buckets[minute%dropMinutes]
	if slot.Minute != minute {
		*slot = bucket{Minute: minute}
	}
	slot.Rows += rows
}

func (d *drops) LastHour() int64 {
	minute := nowMinute()
	var total int64
	for _, slot := range d.Buckets {
		if minute-slot.Minute < dropMinutes {
			total += slot.Rows
		}
	}
	return total
}

func nowMinute() int64 {
	return time.Now().Unix() / 60
}
