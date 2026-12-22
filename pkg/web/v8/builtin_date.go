package v8

import (
	"context"
	"math"
	"time"

	"godeep/pkg/web/v8/value"
)

func (iso *Isolate) installDate() {
	dp := iso.dateProto

	getDate := func(this value.Value) (*value.JSDate, bool) {
		if this.Kind == value.KindObject && this.Obj != nil && this.Obj.DateData != nil {
			return this.Obj.DateData, true
		}
		return nil, false
	}

	toTime := func(ms float64) time.Time {
		sec := int64(math.Floor(ms / 1000))
		nsec := int64((ms - float64(sec)*1000) * 1e6)
		return time.Unix(sec, nsec)
	}

	dp.Set("getTime", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if d, ok := getDate(this); ok {
			return value.FromNumber(d.Ms), nil
		}
		return value.FromNumber(math.NaN()), nil
	}))
	dp.Set("valueOf", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		if d, ok := getDate(this); ok {
			return value.FromNumber(d.Ms), nil
		}
		return value.FromNumber(math.NaN()), nil
	}))
	dp.Set("toISOString", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok || math.IsNaN(d.Ms) {
			return value.FromString("Invalid Date"), nil
		}
		t := toTime(d.Ms).UTC()
		return value.FromString(t.Format("2006-01-02T15:04:05.000Z")), nil
	}))
	dp.Set("toUTCString", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok || math.IsNaN(d.Ms) {
			return value.FromString("Invalid Date"), nil
		}
		t := toTime(d.Ms).UTC()
		return value.FromString(t.Format("Mon, 02 Jan 2006 15:04:05 GMT")), nil
	}))
	dp.Set("toString", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok || math.IsNaN(d.Ms) {
			return value.FromString("Invalid Date"), nil
		}
		t := toTime(d.Ms)
		return value.FromString(t.Format("Mon Jan 02 2006 15:04:05 GMT-0700 (MST)")), nil
	}))
	dp.Set("toJSON", value.FromNative(func(ctx context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok || math.IsNaN(d.Ms) {
			return value.Null(), nil
		}
		t := toTime(d.Ms).UTC()
		return value.FromString(t.Format("2006-01-02T15:04:05.000Z")), nil
	}))
	dp.Set("getTimezoneOffset", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok || math.IsNaN(d.Ms) {
			return value.FromNumber(math.NaN()), nil
		}
		_, off := toTime(d.Ms).Zone()
		return value.Smi(int32(-off / 60)), nil
	}))
	dp.Set("getFullYear", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok || math.IsNaN(d.Ms) {
			return value.FromNumber(math.NaN()), nil
		}
		return value.Smi(int32(toTime(d.Ms).Year())), nil
	}))
	dp.Set("getUTCFullYear", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok || math.IsNaN(d.Ms) {
			return value.FromNumber(math.NaN()), nil
		}
		return value.Smi(int32(toTime(d.Ms).UTC().Year())), nil
	}))
	dp.Set("getMonth", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok || math.IsNaN(d.Ms) {
			return value.FromNumber(math.NaN()), nil
		}
		return value.Smi(int32(toTime(d.Ms).Month() - 1)), nil
	}))
	dp.Set("getUTCMonth", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok || math.IsNaN(d.Ms) {
			return value.FromNumber(math.NaN()), nil
		}
		return value.Smi(int32(toTime(d.Ms).UTC().Month() - 1)), nil
	}))
	dp.Set("getDate", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok || math.IsNaN(d.Ms) {
			return value.FromNumber(math.NaN()), nil
		}
		return value.Smi(int32(toTime(d.Ms).Day())), nil
	}))
	dp.Set("getUTCDate", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok || math.IsNaN(d.Ms) {
			return value.FromNumber(math.NaN()), nil
		}
		return value.Smi(int32(toTime(d.Ms).UTC().Day())), nil
	}))
	dp.Set("getDay", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok || math.IsNaN(d.Ms) {
			return value.FromNumber(math.NaN()), nil
		}
		return value.Smi(int32(toTime(d.Ms).Weekday())), nil
	}))
	dp.Set("getHours", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok || math.IsNaN(d.Ms) {
			return value.FromNumber(math.NaN()), nil
		}
		return value.Smi(int32(toTime(d.Ms).Hour())), nil
	}))
	dp.Set("getMinutes", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok || math.IsNaN(d.Ms) {
			return value.FromNumber(math.NaN()), nil
		}
		return value.Smi(int32(toTime(d.Ms).Minute())), nil
	}))
	dp.Set("getSeconds", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok || math.IsNaN(d.Ms) {
			return value.FromNumber(math.NaN()), nil
		}
		return value.Smi(int32(toTime(d.Ms).Second())), nil
	}))
	dp.Set("getMilliseconds", value.FromNative(func(_ context.Context, this value.Value, _ []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok || math.IsNaN(d.Ms) {
			return value.FromNumber(math.NaN()), nil
		}
		return value.Smi(int32(toTime(d.Ms).Nanosecond() / 1e6)), nil
	}))
	dp.Set("setTime", value.FromNative(func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		d, ok := getDate(this)
		if !ok {
			return value.FromNumber(math.NaN()), nil
		}
		ms := math.NaN()
		if len(args) > 0 {
			ms = args[0].ToNumber()
		}
		d.Ms = ms
		return value.FromNumber(ms), nil
	}))

	parseDateString := func(s string) float64 {
		layouts := []string{
			time.RFC3339Nano,
			time.RFC3339,
			"2006-01-02T15:04:05.000Z",
			"2006-01-02T15:04:05Z",
			"2006-01-02",
			time.RFC1123,
			time.RFC1123Z,
			time.RFC822,
			time.RFC850,
			time.ANSIC,
			"Mon, 02 Jan 2006 15:04:05 GMT",
			"Mon Jan 02 2006 15:04:05 GMT-0700 (MST)",
		}
		for _, layout := range layouts {
			if t, err := time.Parse(layout, s); err == nil {
				return float64(t.UnixMilli())
			}
		}
		return math.NaN()
	}

	dateCtor := iso.newNativeCtor("Date", dp, func(_ context.Context, this value.Value, args []value.Value) (value.Value, error) {
		var ms float64
		switch len(args) {
		case 0:
			ms = float64(time.Now().UnixMilli())
		case 1:
			if args[0].Kind == value.KindString {
				ms = parseDateString(args[0].Str)
			} else if args[0].Kind == value.KindObject && args[0].Obj != nil && args[0].Obj.DateData != nil {
				ms = args[0].Obj.DateData.Ms
			} else {
				ms = args[0].ToNumber()
			}
		default:
			yr := int(args[0].ToInt32())
			if yr >= 0 && yr <= 99 {
				yr += 1900
			}
			mo := int(args[1].ToInt32()) + 1
			day := 1
			if len(args) > 2 {
				day = int(args[2].ToInt32())
			}
			hr, mn, sc, msc := 0, 0, 0, 0
			if len(args) > 3 {
				hr = int(args[3].ToInt32())
			}
			if len(args) > 4 {
				mn = int(args[4].ToInt32())
			}
			if len(args) > 5 {
				sc = int(args[5].ToInt32())
			}
			if len(args) > 6 {
				msc = int(args[6].ToInt32())
			}
			t := time.Date(yr, time.Month(mo), day, hr, mn, sc, msc*1e6, time.Local)
			ms = float64(t.UnixMilli())
		}
		obj := value.NewObject(iso.shapes, dp)
		if this.Kind == value.KindObject && this.Obj != nil {
			obj = this.Obj
		}
		obj.DateData = &value.JSDate{Ms: ms}
		return value.FromObject(obj), nil
	})

	dateCtor.Props.Set("now", value.FromNative(func(_ context.Context, _ value.Value, _ []value.Value) (value.Value, error) {
		return value.FromNumber(float64(time.Now().UnixMilli())), nil
	}))
	dateCtor.Props.Set("parse", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.NaN()), nil
		}
		return value.FromNumber(parseDateString(args[0].ToString())), nil
	}))
	dateCtor.Props.Set("UTC", value.FromNative(func(_ context.Context, _ value.Value, args []value.Value) (value.Value, error) {
		if len(args) == 0 {
			return value.FromNumber(math.NaN()), nil
		}
		yr := int(args[0].ToInt32())
		if yr >= 0 && yr <= 99 {
			yr += 1900
		}
		mo := 1
		if len(args) > 1 {
			mo = int(args[1].ToInt32()) + 1
		}
		day := 1
		if len(args) > 2 {
			day = int(args[2].ToInt32())
		}
		hr, mn, sc, msc := 0, 0, 0, 0
		if len(args) > 3 {
			hr = int(args[3].ToInt32())
		}
		if len(args) > 4 {
			mn = int(args[4].ToInt32())
		}
		if len(args) > 5 {
			sc = int(args[5].ToInt32())
		}
		if len(args) > 6 {
			msc = int(args[6].ToInt32())
		}
		t := time.Date(yr, time.Month(mo), day, hr, mn, sc, msc*1e6, time.UTC)
		return value.FromNumber(float64(t.UnixMilli())), nil
	}))

	iso.global.Set("Date", value.FromFunc(dateCtor))
}
