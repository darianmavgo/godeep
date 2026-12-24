package ignition

import (
	"strconv"

	"godeep/pkg/web/v8/value"
)

// legacyOf is what o has of its own beside its ordinary properties, or nil.
func legacyOf(o *value.Object) *value.Legacy {
	i := o.Shape.Lookup(value.LegacyKey)
	if i < 0 {
		return nil
	}
	l, _ := o.Slots[i].Obj().Data.(*value.Legacy)
	if l == nil || l.Off() {
		return nil
	}
	return l
}

// legacyOwn is exoticOwn for an object with such properties.
func legacyOwn(ctx Ctx, l *value.Legacy, o *value.Object, key string) (*Desc, bool, error) {
	if value.IsSymbolKey(key) {
		return nil, false, nil
	}
	if i, ok := value.ParseIndex(key); ok {
		n, err := l.Len(ctx, o)
		if err != nil || i >= n {
			return nil, true, err
		}
		v, err := l.At(ctx, o, i)
		f := value.Configurable | value.Enumerable
		if l.Set != nil {
			f |= value.Writable
		}
		return data(v, f), true, err
	}
	if l.Get != nil {
		if v, ok, err := l.Get(ctx, o, key); ok || err != nil {
			return data(v, value.Configurable), true, err
		}
	}
	return nil, false, nil
}

// legacySet begins to set key of o. done is false if what o inherits has a say
// in it or key is an ordinary property.
func legacySet(ctx Ctx, h Host, l *value.Legacy, o *value.Object, key string, val V) (done, ok bool, err error) {
	if value.IsSymbolKey(key) {
		return false, false, nil
	}
	if i, is := value.ParseIndex(key); is {
		if l.Set != nil {
			return true, true, l.Set(ctx, o, i, val)
		}
		return true, false, nil
	}
	if l.Get == nil {
		return false, false, nil
	}
	if _, is, err := l.Get(ctx, o, key); !is || err != nil {
		return err != nil, false, err
	}
	in, err := Has(ctx, h, o.Proto.Self(), key)
	return !in || err != nil, false, err
}

// legacyRefuses is the error of a write of key, or nil if it is ordinary.
func legacyRefuses(ctx Ctx, h Host, l *value.Legacy, o *value.Object, key string) error {
	if value.IsSymbolKey(key) {
		return nil
	}
	if i, is := value.ParseIndex(key); is {
		if l.Set != nil {
			return nil
		}
		return Throw(h, "TypeError", "Failed to set an indexed property [%d] on '%s': Indexed property setter is not supported.", i, l.Iface)
	}
	if l.Get == nil {
		return nil
	}
	if _, is, err := l.Get(ctx, o, key); !is || err != nil {
		return err
	}
	return Throw(h, "TypeError", "Failed to set a named property '%s' on '%s': Named property setter is not supported.", key, l.Iface)
}

// legacyKeys are the numbers that o has.
func legacyKeys(ctx Ctx, l *value.Legacy, o *value.Object) ([]string, error) {
	n, err := l.Len(ctx, o)
	if err != nil {
		return nil, err
	}
	keys := make([]string, n)
	for i := range keys {
		keys[i] = strconv.Itoa(i)
	}
	return keys, nil
}
