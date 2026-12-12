package main

func clip(s string, i int) string { return s[max(0, i-4):min(len(s), i+12)] }

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}
