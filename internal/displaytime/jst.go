// Package displaytime formats human-facing timestamps independently of the host.
package displaytime

import "time"

var jst = time.FixedZone("JST", 9*60*60)

func JST(t time.Time) time.Time { return t.In(jst) }

func DateTime(t time.Time) string { return JST(t).Format(time.DateTime + " MST") }

func Hour(t time.Time) string { return JST(t).Format("15:04") }

func OptionalUnix(seconds int64) string {
	if seconds == 0 {
		return "なし"
	}
	return DateTime(time.Unix(seconds, 0))
}
