package scheduler

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// CronExpr 解析标准 5 段 Cron：分 时 日 月 周（0=周日）。
// 支持 *、逗号列表、范围 a-b、步长 */n 与 a-b/n；不支持秒字段与问号。
type CronExpr struct {
	minute, hour, day, month, weekday map[int]struct{}
}

// ParseCron 解析表达式；非法输入返回错误。
func ParseCron(expr string) (*CronExpr, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return nil, fmt.Errorf("%w: 需要 5 段 Cron", ErrInvalidArgument)
	}
	minute, err := parseField(fields[0], 0, 59)
	if err != nil {
		return nil, err
	}
	hour, err := parseField(fields[1], 0, 23)
	if err != nil {
		return nil, err
	}
	day, err := parseField(fields[2], 1, 31)
	if err != nil {
		return nil, err
	}
	month, err := parseField(fields[3], 1, 12)
	if err != nil {
		return nil, err
	}
	weekday, err := parseField(fields[4], 0, 6)
	if err != nil {
		return nil, err
	}
	return &CronExpr{minute: minute, hour: hour, day: day, month: month, weekday: weekday}, nil
}

// Matches 判断 t（本地时区）是否命中该表达式。
func (c *CronExpr) Matches(t time.Time) bool {
	if c == nil {
		return false
	}
	_, okM := c.minute[t.Minute()]
	_, okH := c.hour[t.Hour()]
	_, okD := c.day[t.Day()]
	_, okMo := c.month[int(t.Month())]
	_, okW := c.weekday[int(t.Weekday())]
	return okM && okH && okD && okMo && okW
}

func parseField(field string, min, max int) (map[int]struct{}, error) {
	out := make(map[int]struct{})
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("%w: 空字段", ErrInvalidArgument)
		}
		step := 1
		base := part
		if i := strings.IndexByte(part, '/'); i >= 0 {
			base = part[:i]
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n <= 0 {
				return nil, fmt.Errorf("%w: 非法步长", ErrInvalidArgument)
			}
			step = n
		}
		var start, end int
		switch {
		case base == "*":
			start, end = min, max
		case strings.Contains(base, "-"):
			bounds := strings.SplitN(base, "-", 2)
			a, err1 := strconv.Atoi(bounds[0])
			b, err2 := strconv.Atoi(bounds[1])
			if err1 != nil || err2 != nil || a < min || b > max || a > b {
				return nil, fmt.Errorf("%w: 非法范围", ErrInvalidArgument)
			}
			start, end = a, b
		default:
			v, err := strconv.Atoi(base)
			if err != nil || v < min || v > max {
				return nil, fmt.Errorf("%w: 非法取值", ErrInvalidArgument)
			}
			start, end = v, v
		}
		for v := start; v <= end; v += step {
			out[v] = struct{}{}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: 无有效取值", ErrInvalidArgument)
	}
	return out, nil
}
