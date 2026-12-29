package utils

import "time"

// DateEqual 判断两个时间是否落在同一天（忽略时分秒）。
// date1: 第一个时间；date2: 第二个时间。
func DateEqual(date1, date2 time.Time) bool {
	y1, m1, d1 := date1.Date()
	y2, m2, d2 := date2.Date()
	return y1 == y2 && m1 == m2 && d1 == d2
}
