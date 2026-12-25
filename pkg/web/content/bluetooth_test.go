package content

import "testing"

// TestBluetoothUUID has answers of Chromium 162.
func TestBluetoothUUID(t *testing.T) {
	p := loadHTML(t, `<!doctype html>`)
	evals(t, p, [][2]string{
		{`BluetoothUUID.getService("heart_rate") + " " + BluetoothUUID.getService(0xADEADBEEF)`, "0000180d-0000-1000-8000-00805f9b34fb deadbeef-0000-1000-8000-00805f9b34fb"},
		{`BluetoothUUID.getCharacteristic("date_utc") + " " + BluetoothUUID.getDescriptor("time_trigger_setting")`, "00002aed-0000-1000-8000-00805f9b34fb 0000290e-0000-1000-8000-00805f9b34fb"},
		{`try { BluetoothUUID.getDescriptor("heart_rate") } catch (e) { e.name + ": " + e.message }`, "TypeError: Failed to execute 'getDescriptor' on 'BluetoothUUID': Invalid Descriptor name: 'heart_rate'. It must be a valid UUID alias (e.g. 0x1234), UUID (lowercase hex characters e.g. '00001234-0000-1000-8000-00805f9b34fb'), or recognized standard name from https://www.bluetooth.com/specifications/gatt/descriptors e.g. 'gatt.characteristic_presentation_format'."},
		{`try { BluetoothUUID.canonicalUUID(-1) } catch (e) { e.message }`, "Failed to execute 'canonicalUUID' on 'BluetoothUUID': Value is outside the 'unsigned long' value range."},
		{`try { new BluetoothUUID } catch (e) { e.message }`, "Failed to construct 'BluetoothUUID': Illegal constructor"},
	})
}
