package config

import (
	"bytes"
	"cmp"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	asHex = iota
	asDec
	asHex2
	asBytes
	asText
	asKey
)

const lowByte, fitBits = 8, 16

type jsonSpec struct {
	key, field string
	kind       int
	def        string
}

type packetSpec struct {
	name, field string
	fields      []jsonSpec
}

func hexBytes(b []byte) string { return "0x" + hex.EncodeToString(b) }

// ExportJSON encodes c in the Config Builder JSON format, byte for byte as
// py-opendisplay config_to_json with json.dumps(indent=2). The output holds the
// encryption key of packet 0x27 in plain hex, as the Python format does.
func ExportJSON(c *Config) ([]byte, error) {
	missingRequired := c.System == nil || c.Manufacturer == nil || c.Power == nil
	if missingRequired {
		return nil, errors.New("config is missing required packets")
	}
	// Step 1: Write the JSON text in the key order of Python.
	var b bytes.Buffer
	fmt.Fprintf(&b, "{\n  \"version\": %d,\n  \"minor_version\": 1,\n  \"packets\": [", c.Version)
	sep := ""
	for typ, spec := range &packetSpecs {
		for _, v := range c.packetsOf(byte(typ)) {
			fmt.Fprintf(&b, "%s\n    {\n      \"id\": \"%d\",\n      \"name\": %s,\n      \"fields\": {", sep, typ, pyQuote(spec.name))
			sep = ","
			for j, f := range spec.fields {
				if j > 0 {
					b.WriteByte(',')
				}
				fmt.Fprintf(&b, "\n        %s: %s", pyQuote(f.key), pyQuote(f.text(v)))
			}
			b.WriteString("\n      }\n    }")
		}
	}
	at := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	fmt.Fprintf(&b, "\n  ],\n  \"exported_at\": %s,\n  \"exported_by\": \"py-opendisplay\"", pyQuote(at))
	if len(c.LengthPrefixed) > 0 {
		b.WriteString(",\n  \"length_prefixed_packets\": [")
		for i, p := range c.LengthPrefixed {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, "\n    {\n      \"number\": %d,\n      \"id\": \"%d\",\n      \"body\": \"%s\"\n    }",
				p.Number, p.Type, hexBytes(p.Body))
		}
		b.WriteString("\n  ]")
	}
	if len(c.FindMyRaw) > 0 {
		fmt.Fprintf(&b, ",\n  \"findmy_config_raw\": \"%s\"", hexBytes(c.FindMyRaw))
	}
	if len(c.UnparsedTail) > 0 {
		fmt.Fprintf(&b, ",\n  \"unparsed_tail\": \"%s\"", hexBytes(c.UnparsedTail))
	}
	b.WriteString("\n}")
	return b.Bytes(), nil
}

var packetSpecs = [PacketFindMy]packetSpec{
	PacketSystem: {"system_config", "System", []jsonSpec{
		{"ic_type", "ICType", asDec, "0"},
		{"communication_modes", "CommunicationModes", asHex, "0"},
		{"device_flags", "DeviceFlags", asHex, "0"},
		{"pwr_pin", "PwrPin", asHex2, "0xff"},
		{"pwr_pin_2", "PwrPin2", asHex2 | lowByte, "0xff"},
		{"pwr_pin_3", "PwrPin3", asHex2 | lowByte, "0xff"},
		{"reserved", "", asHex, "0x0"},
	}},
	PacketManufacturer: {"manufacturer_data", "Manufacturer", []jsonSpec{
		{"manufacturer_id", "ManufacturerID", asDec, "0"},
		{"board_type", "BoardType", asDec, "0"},
		{"board_revision", "BoardRevision", asHex, "0"},
		{"simple_config_driver_index", "SimpleConfigDriverIndex", asDec, "0"},
		{"simple_config_display_index", "SimpleConfigDisplayIndex", asDec, "0"},
		{"simple_config_power_index", "SimpleConfigPowerIndex", asDec, "0"},
		{"simple_config_configured_at", "SimpleConfigConfiguredAt", asDec | fitBits, "0"},
		{"firmware_flags", "Reserved.0", asHex, "0"},
		{"reserved", "", asHex, "0x0"},
	}},
	PacketPower: {"power_option", "Power", []jsonSpec{
		{"power_mode", "PowerMode", asDec, "0"},
		{"battery_capacity_mah", "BatteryCapacityMAh", asHex | fitBits, "0"},
		{"sleep_timeout_ms", "SleepTimeoutMs", asHex, "0"},
		{"tx_power", "TxPower", asHex, "0"},
		{"sleep_flags", "SleepFlags", asHex, "0"},
		{"battery_sense_pin", "BatterySensePin", asHex, "0xff"},
		{"battery_sense_enable_pin", "BatterySenseEnablePin", asHex, "0xff"},
		{"battery_sense_flags", "BatterySenseFlags", asHex, "0"},
		{"capacity_estimator", "CapacityEstimator", asDec, "0"},
		{"voltage_scaling_factor", "VoltageScalingFactor", asHex, "0"},
		{"deep_sleep_current_ua", "DeepSleepCurrentUA", asHex, "0"},
		{"deep_sleep_time_seconds", "DeepSleepTimeSeconds", asHex, "0"},
		{"charge_enable_pin", "ChargeEnablePin", asHex, "0xff"},
		{"charge_state_pin", "ChargeStatePin", asHex, "0xff"},
		{"charger_flags", "ChargerFlags", asHex, "0"},
		{"min_wake_time_seconds", "MinWakeTimeSeconds", asHex, "0"},
		{"screen_timeout_seconds", "ScreenTimeoutSeconds", asHex, "0"},
		{"reserved", "Reserved", asBytes, ""},
	}},
	PacketDisplay: {"display", "Displays", []jsonSpec{
		{"instance_number", "InstanceNumber", asHex, "0"},
		{"display_technology", "DisplayTechnology", asDec, "0"},
		{"panel_ic_type", "PanelICType", asDec, "0"},
		{"pixel_width", "PixelWidth", asHex, "0"},
		{"pixel_height", "PixelHeight", asHex, "0"},
		{"active_width_mm", "ActiveWidthMm", asHex, "0"},
		{"active_height_mm", "ActiveHeightMm", asHex, "0"},
		{"legacy_tagtype", "TagType", asHex, "0"},
		{"rotation", "Rotation", asDec, "0"},
		{"reset_pin", "ResetPin", asHex, "0xff"},
		{"busy_pin", "BusyPin", asHex, "0xff"},
		{"dc_pin", "DCPin", asHex, "0xff"},
		{"cs_pin", "CSPin", asHex2, "0xff"},
		{"data_pin", "DataPin", asHex, "0xff"},
		{"partial_update_support", "PartialUpdateSupport", asDec, "0"},
		{"color_scheme", "ColorScheme", asDec, "0"},
		{"transmission_modes", "TransmissionModes", asHex, "0"},
		{"clk_pin", "ClkPin", asHex, "0xff"},
		{"cs_pin_2", "ReservedPins.0", asHex | lowByte, "0"},
		{"reserved_pin_3", "ReservedPins.1", asHex | lowByte, "0"},
		{"reserved_pin_4", "ReservedPins.2", asHex | lowByte, "0"},
		{"reserved_pin_5", "ReservedPins.3", asHex | lowByte, "0"},
		{"reserved_pin_6", "ReservedPins.4", asHex | lowByte, "0"},
		{"reserved_pin_7", "ReservedPins.5", asHex | lowByte, "0"},
		{"reserved_pin_8", "ReservedPins.6", asHex | lowByte, "0"},
		{"full_update_mC", "FullUpdateMC", asHex, "0"},
		{"frame_split", "Reserved.0", asDec, "0"},
		{"frame_scan", "Reserved.1", asDec, "0"},
		{"part_width", "Reserved.2:4", asDec, "0"},
		{"part_stride", "Reserved.4:6", asDec, "0"},
		{"plane_invert", "Reserved.6", asDec, "0"},
		{"pixel_pack", "Reserved.7", asDec, "0"},
		{"row_order", "Reserved.8", asDec, "0"},
		{"reserved", "Reserved.9:13", asBytes, ""},
	}},
	PacketLED: {"led", "LEDs", []jsonSpec{
		{"instance_number", "InstanceNumber", asHex, "0"},
		{"led_type", "LedType", asDec, "0"},
		{"led_1_r", "Led1R", asHex, "0"},
		{"led_2_g", "Led2G", asHex, "0"},
		{"led_3_b", "Led3B", asHex, "0"},
		{"led_4", "Led4", asHex, "0"},
		{"led_flags", "LedFlags", asHex, "0"},
		{"reserved", "", asHex, "0x0"},
	}},
	PacketSensor: {"sensor", "Sensors", []jsonSpec{
		{"instance_number", "InstanceNumber", asHex, "0"},
		{"sensor_type", "SensorType", asDec, "0"},
		{"bus_id", "BusID", asHex, "0"},
		{"i2c_addr_7bit", "I2CAddr7Bit", asHex2 | lowByte, "0"},
		{"msd_data_start_byte", "MSDDataStartByte", asHex | lowByte, "0"},
		{"reserved", "", asHex, "0x0"},
	}},
	PacketDataBus: {"databus", "DataBuses", []jsonSpec{
		{"instance_number", "InstanceNumber", asHex, "0"},
		{"bus_type", "BusType", asDec, "0"},
		{"pin_1", "Pin1", asHex, "0xff"},
		{"pin_2", "Pin2", asHex, "0xff"},
		{"pin_3", "Pin3", asHex, "0xff"},
		{"pin_4", "Pin4", asHex, "0xff"},
		{"pin_5", "Pin5", asHex, "0xff"},
		{"pin_6", "Pin6", asHex, "0xff"},
		{"pin_7", "Pin7", asHex, "0xff"},
		{"bus_speed_hz", "BusSpeedHz", asHex, "0"},
		{"bus_flags", "BusFlags", asHex, "0"},
		{"pullups", "Pullups", asHex, "0"},
		{"pulldowns", "Pulldowns", asHex, "0"},
		{"reserved", "", asHex, "0x0"},
	}},
	PacketBinaryInput: {"binary_input", "BinaryInputs", []jsonSpec{
		{"instance_number", "InstanceNumber", asHex, "0"},
		{"input_type", "InputType", asDec, "0"},
		{"display_as", "DisplayAs", asDec, "0"},
		{"inputpin1", "ReservedPins.0", asHex | lowByte, "0"},
		{"inputpin2", "ReservedPins.1", asHex | lowByte, "0"},
		{"inputpin3", "ReservedPins.2", asHex | lowByte, "0"},
		{"inputpin4", "ReservedPins.3", asHex | lowByte, "0"},
		{"inputpin5", "ReservedPins.4", asHex | lowByte, "0"},
		{"inputpin6", "ReservedPins.5", asHex | lowByte, "0"},
		{"inputpin7", "ReservedPins.6", asHex | lowByte, "0"},
		{"inputpin8", "ReservedPins.7", asHex | lowByte, "0"},
		{"isused", "InputFlags", asHex, "0"},
		{"invert", "Invert", asHex, "0"},
		{"pullups", "Pullups", asHex, "0"},
		{"pulldowns", "Pulldowns", asHex, "0"},
		{"button_data_byte_index", "ButtonDataByteIndex", asHex | lowByte, "0"},
		{"power_off_flags", "PowerOffFlags", asHex | lowByte, "0"},
		{"power_off_hold_sec", "PowerOffHoldSec", asHex | lowByte, "0"},
		{"reserved", "Reserved", asBytes, ""},
	}},
	PacketWifi: {"wifi_config", "Wifi", []jsonSpec{
		{"ssid", "SSID", asText, ""},
		{"password", "Password", asText, ""},
		{"encryption_type", "EncryptionType", asDec | lowByte, "0"},
		{"server_url", "ServerURL", asText, ""},
		{"server_port", "ServerPort", asHex, "2446"},
		{"reserved", "", asHex, "0x0"},
	}},
	PacketSecurity: {"security_config", "Security", []jsonSpec{
		{"encryption_enabled", "EncryptionEnabled", asDec | lowByte, "0"},
		{"encryption_key", "EncryptionKey", asKey, ""},
		{"session_timeout_seconds", "SessionTimeoutSeconds", asDec | fitBits, "0"},
		{"flags", "Flags", asHex2 | lowByte, "0"},
		{"reset_pin", "ResetPin", asHex2 | lowByte, "0xff"},
		{"reserved", "", asHex, "0x0"},
	}},
	PacketTouch: {"touch_controller", "TouchControllers", []jsonSpec{
		{"instance_number", "InstanceNumber", asHex, "0"},
		{"touch_ic_type", "TouchICType", asDec, "0"},
		{"bus_id", "BusID", asHex2, "0xff"},
		{"i2c_addr_7bit", "I2CAddr7Bit", asHex2, "0"},
		{"int_pin", "IntPin", asHex2, "0xff"},
		{"rst_pin", "RstPin", asHex2, "0xff"},
		{"display_instance", "DisplayInstance", asHex, "0"},
		{"flags", "Flags", asHex2, "0"},
		{"poll_interval_ms", "PollIntervalMs", asDec, "0"},
		{"touch_data_start_byte", "TouchDataStartByte", asDec | lowByte, "0"},
		{"enable_pin", "Reserved.0", asHex2 | lowByte, "0"},
		{"reserved", "", asHex, "0x0"},
	}},
	PacketPassiveBuzzer: {"passive_buzzer", "Buzzers", []jsonSpec{
		{"instance_number", "InstanceNumber", asHex, "0"},
		{"drive_pin", "DrivePin", asHex, "0"},
		{"enable_pin", "EnablePin", asHex2, "0xff"},
		{"flags", "Flags", asHex2, "0"},
		{"duty_percent", "DutyPercent", asDec, "0"},
		{"reserved", "", asHex, "0x0"},
	}},
	PacketNFC: {"nfc_config", "NFC", []jsonSpec{
		{"instance_number", "InstanceNumber", asHex, "0"},
		{"nfc_ic_type", "NfcICType", asDec, "0"},
		{"bus_instance", "BusInstance", asHex, "0"},
		{"flags", "Flags", asHex, "0"},
		{"field_detect_pin", "FieldDetectPin", asHex2, "0xff"},
		{"field_detect_mode", "FieldDetectMode", asDec, "0"},
		{"field_detect_active", "FieldDetectActive", asDec, "0"},
		{"field_detect_debounce_ms", "FieldDetectDebounceMs", asHex, "0"},
		{"power_pin", "PowerPin", asHex2, "0xff"},
		{"power_active", "PowerActive", asDec, "0"},
		{"power_on_delay_ms", "PowerOnDelayMs", asHex, "0"},
		{"power_off_delay_ms", "PowerOffDelayMs", asHex, "0"},
		{"adv_button_byte_index", "AdvButtonByteIndex", asDec, "0"},
		{"adv_button_button_id", "AdvButtonButtonID", asHex, "0"},
		{"reserved_pin_1", "ReservedPin1", asHex, "0"},
		{"reserved_pin_2", "ReservedPin2", asHex, "0"},
		{"reserved", "", asHex, "0x0"},
	}},
	PacketFlash: {"flash_config", "Flash", []jsonSpec{
		{"instance_number", "InstanceNumber", asHex, "0"},
		{"flash_ic_type", "FlashICType", asDec, "0"},
		{"bus_instance", "BusInstance", asHex, "0"},
		{"flags", "Flags", asHex, "0"},
		{"mosi_pin", "MOSIPin", asHex2, "0xff"},
		{"sck_pin", "SCKPin", asHex2, "0xff"},
		{"cs_pin", "CSPin", asHex2, "0xff"},
		{"power_pin", "PowerPin", asHex2, "0xff"},
		{"power_active", "PowerActive", asDec, "0"},
		{"power_on_delay_ms", "PowerOnDelayMs", asHex, "0"},
		{"power_off_delay_ms", "PowerOffDelayMs", asHex, "0"},
		{"mode", "Mode", asHex, "0"},
		{"miso_pin", "Reserved.0", asHex2 | lowByte, "0"},
		{"wp_pin", "Reserved.1", asHex2 | lowByte, "0"},
		{"hold_pin", "Reserved.2", asHex2 | lowByte, "0"},
		{"reserved", "", asHex, "0x0"},
	}},
	PacketDataExtended: {"data_extended", "DataExtended", []jsonSpec{
		{"manufacturer_name", "ManufacturerName", asText, ""},
		{"model_name", "ModelName", asText, ""},
		{"serial_number", "SerialNumber", asText, ""},
		{"friendly_name", "FriendlyName", asText, ""},
		{"device_location", "DeviceLocation", asText, ""},
		{"device_id", "DeviceID", asText, ""},
		{"custom_string_1", "CustomString1", asText, ""},
		{"custom_string_2", "CustomString2", asText, ""},
		{"custom_string_3", "CustomString3", asText, ""},
	}},
}

// text gives the JSON string of field f of the packet v. A field with no Go
// field gives its default.
func (f jsonSpec) text(v reflect.Value) string {
	if f.field == "" {
		return f.def
	}
	fv := f.value(v)
	switch f.kind &^ (lowByte | fitBits) {
	case asBytes:
		return hexBytes(fv.Bytes())
	case asText:
		return cString(fv.Bytes())
	case asKey:
		return hex.EncodeToString(fv.Bytes())
	case asDec:
		return strconv.FormatUint(uintOf(fv), 10)
	case asHex2:
		return fmt.Sprintf("0x%02x", uintOf(fv))
	}
	return fmt.Sprintf("0x%x", uintOf(fv))
}

// value gives the field of the packet v that f names. A name "F.N" gives
// element N of the array F, and "F.N:M" gives its elements N to M-1.
func (f jsonSpec) value(v reflect.Value) reflect.Value {
	name, elem, isElem := strings.Cut(f.field, ".")
	fv := v.FieldByName(name)
	if !isElem {
		return fv
	}
	from, to, isRange := strings.Cut(elem, ":")
	i, _ := strconv.Atoi(from)
	if !isRange {
		return fv.Index(i)
	}
	j, _ := strconv.Atoi(to)
	return fv.Slice(i, j)
}

// uintOf gives the value of fv: an unsigned integer or little-endian bytes.
func uintOf(fv reflect.Value) uint64 {
	if fv.CanUint() {
		return fv.Uint()
	}
	var x uint64
	for i, b := range fv.Bytes() {
		x |= uint64(b) << (8 * i)
	}
	return x
}

// pyQuote gives s as a JSON string with ASCII escapes, as Python json.dumps does.
func pyQuote(s string) string {
	// Step 1: write each rune, escaped as Python does.
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		// Step 1.1: keep ASCII, write other runes as \u.
		case r >= 0x20 && r <= 0x7e:
			b.WriteRune(r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			r -= 0x10000
			fmt.Fprintf(&b, `\u%04x\u%04x`, 0xd800+(r>>10), 0xdc00+(r&0x3ff))
		}
	}
	b.WriteByte('"')
	return b.String()
}

// ImportJSON decodes a Config Builder JSON document with the rules and defaults
// of py-opendisplay config_from_json. It needs system, manufacturer, power and a
// display. A set key not of 16 bytes fails. A value too big for its field
// fails, but some 8-bit fields keep the low 8 bits.
func ImportJSON(data []byte) (*Config, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, err
	}
	c := &Config{Version: 1}
	if raw, ok := top["version"]; ok {
		v, err := pyInt(decodeAny(raw))
		notUint8 := err != nil || v < 0 || v > 0xFF
		if notUint8 {
			return nil, fmt.Errorf("version must be an integer 0..255")
		}
		c.Version = uint8(v)
	}
	if err := c.importPackets(top); err != nil {
		return nil, err
	}
	if m := c.missing(true); len(m) > 0 {
		return nil, fmt.Errorf("missing required packet(s): %s", strings.Join(m, ", "))
	}
	if err := c.importRaw(top); err != nil {
		return nil, err
	}
	return c, nil
}

// importPackets decodes the "packets" list of top into c. A missing list is no
// error.
func (c *Config) importPackets(top map[string]json.RawMessage) error {
	raw, ok := top["packets"]
	if !ok {
		return nil
	}
	packets, ok := decodeAny(raw).([]any)
	if !ok {
		return errors.New("packets is not a list")
	}
	for _, item := range packets {
		if err := c.importItem(item); err != nil {
			return err
		}
	}
	return nil
}

// importItem adds one entry of the JSON "packets" list to c.
func (c *Config) importItem(item any) error {
	pkt, ok := item.(map[string]any)
	if !ok {
		return errors.New("packet is not an object")
	}
	id, err := pyIntID(pkt["id"])
	if err != nil {
		return err
	}
	fields := map[string]any{}
	if f, present := pkt["fields"]; present {
		if fields, ok = f.(map[string]any); !ok {
			return fmt.Errorf("packet %d: fields is not an object", id)
		}
	}
	r := &fieldReader{f: fields}
	c.importPacket(id, r)
	return r.err
}

// importRaw decodes the FindMy bytes, the length-prefixed packets and the
// unparsed tail of top into c. It skips a key that is missing or null.
func (c *Config) importRaw(top map[string]json.RawMessage) (err error) {
	if raw, ok := top["findmy_config_raw"]; ok && !isNull(raw) {
		if c.FindMyRaw, err = parseFindMyRaw(decodeAny(raw)); err != nil {
			return err
		}
	}
	if raw, ok := top["length_prefixed_packets"]; ok && !isNull(raw) {
		if c.LengthPrefixed, err = parseLengthPrefixed(raw); err != nil {
			return err
		}
	}
	if raw, ok := top["unparsed_tail"]; ok && !isNull(raw) {
		c.UnparsedTail, err = parseTail(raw)
	}
	return err
}

// parseTail gives the bytes of the "unparsed_tail" hex string. A 0x prefix is optional.
func parseTail(raw json.RawMessage) ([]byte, error) {
	text, err := pyStr(decodeAny(raw))
	if err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	tail, err := pyFromHex(cutHexPrefix(text))
	if err != nil {
		return nil, fmt.Errorf("unparsed_tail is not a hex string: %s", pyRepr(firstRunes(text, 32)))
	}
	return tail, nil
}

// importPacket decodes the fields of packet id into c. It ignores an unknown id.
// r keeps the first field error.
func (c *Config) importPacket(id int64, r *fieldReader) {
	if id != int64(byte(id)) {
		return
	}
	v, ok := c.newPacket(byte(id))
	if !ok {
		return
	}
	for _, f := range packetSpecs[id].fields {
		r.read(v, f)
	}
	if id == PacketDisplay && !r.hasAny(layoutKeys) {
		r.hexInto(v.FieldByName("Reserved").Bytes(), "reserved")
	}
}

var layoutKeys = []string{"frame_split", "frame_scan", "part_width", "part_stride", "plane_invert", "pixel_pack", "row_order"}

var oldKeys = map[string]string{
	"cs_pin_2": "reserved_pin_2", "isused": "input_flags",
	"inputpin1": "reserved_pin_1", "inputpin2": "reserved_pin_2", "inputpin3": "reserved_pin_3", "inputpin4": "reserved_pin_4",
	"inputpin5": "reserved_pin_5", "inputpin6": "reserved_pin_6", "inputpin7": "reserved_pin_7", "inputpin8": "reserved_pin_8",
}

// UnknownFields gives the fields and packets of a JSON document that
// [ImportJSON] skips, for example "display.new_field" or "packet 45", and the packets above
// the limit of [Serialize], as "display 5". It gives names only, never a value.
func UnknownFields(data []byte) []string {
	var top map[string]json.RawMessage
	if json.Unmarshal(data, &top) != nil {
		return nil
	}
	packets, _ := decodeAny(top["packets"]).([]any)
	var out []string
	count := map[int64]int{}
	for _, item := range packets {
		pkt, _ := item.(map[string]any)
		id, err := pyIntID(pkt["id"])
		if err != nil {
			continue
		}
		field := new(Config).packetField(byte(id))
		if !field.IsValid() || id != int64(byte(id)) {
			out = append(out, fmt.Sprintf("packet %d", id))
			continue
		}
		count[id]++
		if field.Kind() == reflect.Slice && count[id] > maxInstances {
			out = append(out, fmt.Sprintf("%s %d", packetSpecs[id].name, count[id]))
		}
		fields, _ := pkt["fields"].(map[string]any)
		for key := range fields {
			if !packetSpecs[id].knows(key) {
				out = append(out, packetSpecs[id].name+"."+key)
			}
		}
	}
	if len(out) > 1 {
		slices.Sort(out)
	}
	return slices.Compact(out)
}

// knows reports whether the packet has a field key, by its name or its old name.
func (s packetSpec) knows(key string) bool {
	return slices.ContainsFunc(s.fields, func(f jsonSpec) bool {
		old, renamed := oldKeys[f.key]
		return f.key == key || renamed && old == key
	})
}

type fieldReader struct {
	f   map[string]any
	err error
}

// get gives the field key, by its name or its old name, or the string def when
// it is absent.
func (r *fieldReader) get(key, def string) any {
	if v, ok := r.f[key]; ok {
		return v
	}
	if old, ok := oldKeys[key]; ok {
		return r.get(old, def)
	}
	return def
}

// hasAny reports whether one of keys is present.
func (r *fieldReader) hasAny(keys []string) bool {
	return slices.ContainsFunc(keys, func(key string) bool { _, ok := r.f[key]; return ok })
}

// fail records the error of the field key. Only the first error stays.
func (r *fieldReader) fail(key string, err error) {
	if r.err == nil {
		r.err = fmt.Errorf("field %s: %w", key, err)
	}
}

// cString copies the string field key into dst, NUL-padded. It fails when the string is longer than dst.
func (r *fieldReader) cString(dst []byte, key string) {
	s := r.str(key)
	if len(s) > len(dst) {
		r.fail(key, fmt.Errorf("%d bytes, at most %d", len(s), len(dst)))
	}
	clear(dst)
	copy(dst, s)
}

// int gives the field key as Python int() does, or def when it is absent.
func (r *fieldReader) int(key, def string) int64 {
	v, err := pyInt(r.get(key, def))
	if err != nil {
		r.fail(key, err)
	}
	return v
}

// bits gives the field key, or 0 and an error when it does not fit in n bits.
func (r *fieldReader) bits(key, def string, n uint) uint64 {
	v := r.int(key, def)
	if v < 0 || uint64(v) >= 1<<n {
		r.fail(key, fmt.Errorf("value %d does not fit in %d bits", v, n))
		return 0
	}
	return uint64(v)
}

// num gives the field key, or 0 and an error when it is out of the range of n bits.
func (r *fieldReader) num(key, def string, n uint) uint64 {
	max := uint64(1)<<n - 1
	v := r.int(key, def)
	if v < 0 || uint64(v) > max {
		r.fail(key, fmt.Errorf("value %d out of range 0..%d", v, max))
		return 0
	}
	return uint64(v)
}

// mask8 gives the low 8 bits of the field key, with no range check.
func (r *fieldReader) mask8(key, def string) uint8 { return uint8(r.int(key, def)) }

// read sets field f of the packet v from the JSON field f.key, as the kind of
// f says. An error of the encryption key replaces an earlier error.
func (r *fieldReader) read(v reflect.Value, f jsonSpec) {
	if f.field == "" {
		return
	}
	fv := f.value(v)
	switch f.kind &^ (lowByte | fitBits) {
	case asBytes:
		r.hexInto(fv.Bytes(), f.key)
		return
	case asText:
		r.cString(fv.Bytes(), f.key)
		return
	case asKey:
		err := r.err
		r.err = nil
		copy(fv.Bytes(), r.key())
		r.err = cmp.Or(r.err, err)
		return
	}
	// Step 1: read the integer in the mode of f, in the bits of the field.
	n := uint(48)
	if fv.CanUint() {
		n = min(n, uint(fv.Type().Bits()))
	} else {
		n = uint(fv.Len()) * 8
	}
	var x uint64
	switch {
	case f.kind&lowByte != 0:
		x = uint64(r.mask8(f.key, f.def))
	case f.kind&fitBits != 0:
		x = r.bits(f.key, f.def, n)
	default:
		x = r.num(f.key, f.def, n)
	}
	// Step 2: store it, little-endian in bytes.
	if fv.CanUint() {
		fv.SetUint(x)
		return
	}
	for i := range fv.Len() {
		fv.Index(i).SetUint(x >> (8 * i) & 0xFF)
	}
}

// str gives the field key as Python str() does, or "" when it is absent.
func (r *fieldReader) str(key string) string {
	s, err := pyStr(r.get(key, ""))
	if err != nil {
		r.fail(key, err)
	}
	return s
}

// hexInto copies the hex string of the field key into dst, with zeros after it.
// An odd count of digits gets a leading 0.
func (r *fieldReader) hexInto(dst []byte, key string) {
	clear(dst)
	text, err := pyStr(r.get(key, "0x0"))
	if err != nil {
		r.fail(key, err)
		return
	}
	text = cutHexPrefix(strings.TrimSpace(text))
	if utf8.RuneCountInString(text)%2 == 1 {
		text = "0" + text
	}
	raw, err := pyFromHex(text)
	if err != nil {
		if r.err == nil {
			r.err = err
		}
		return
	}
	copy(dst, raw)
}

// key gives the 16-byte encryption key, or nil when the value is empty, null,
// false or 0. Another value is an error.
func (r *fieldReader) key() []byte {
	switch v := r.get("encryption_key", "").(type) {
	case string:
		b, err := pyFromHex(v)
		switch {
		case v == "":
			return nil
		case err != nil:
			r.fail("encryption_key", err)
		case len(b) != 16:
			r.fail("encryption_key", fmt.Errorf("key has %d bytes, want 16", len(b)))
		default:
			return b
		}
		return nil
	case nil:
		return nil
	case bool:
		if !v {
			return nil
		}
	case json.Number:
		if f, err := v.Float64(); err == nil && f == 0 {
			return nil
		}
	}
	r.fail("encryption_key", errors.New("value is not a hex string"))
	return nil
}

// decodeAny decodes raw with json.Number for numbers, or gives nil on an error.
func decodeAny(raw json.RawMessage) any {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	_ = d.Decode(&v)
	return v
}

func isNull(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "null" }

// pyInt converts v as Python int() does: a JSON integer, a bool, or a decimal or
// 0x hex string.
func pyInt(v any) (int64, error) {
	switch v := v.(type) {
	case json.Number:
		return strconv.ParseInt(string(v), 10, 64)
	case bool:
		if v {
			return 1, nil
		}
		return 0, nil
	case string:
		s := strings.TrimSpace(v)
		if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
			u, err := strconv.ParseUint(s[2:], 16, 63)
			return int64(u), err
		}
		return strconv.ParseInt(s, 10, 64)
	}
	return 0, fmt.Errorf("not an integer: %s", pyReprValue(v))
}

// pyIntID reads a packet id: an integer, a number cut to an integer, or a
// decimal string. A missing id is an error.
func pyIntID(v any) (int64, error) {
	if n, ok := v.(json.Number); ok {
		if i, err := n.Int64(); err == nil {
			return i, nil
		}
		f, err := n.Float64()
		return int64(f), err
	}
	if s, ok := v.(string); ok {
		return strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	}
	if v == nil {
		return 0, errors.New("packet has no id")
	}
	return pyInt(v)
}

// pyStr converts v as Python str() does for a string, an integer, a bool or None.
func pyStr(v any) (string, error) {
	switch v := v.(type) {
	case string:
		return v, nil
	case json.Number:
		if s := string(v); !strings.ContainsAny(s, ".eE") {
			if s == "-0" {
				return "0", nil
			}
			return s, nil
		}
	case bool:
		if v {
			return "True", nil
		}
		return "False", nil
	case nil:
		return "None", nil
	}
	return "", fmt.Errorf("unsupported value %s", pyReprValue(v))
}

func cutHexPrefix(s string) string {
	if len(s) >= 2 && strings.EqualFold(s[:2], "0x") {
		return s[2:]
	}
	return s
}

// pyFromHex decodes s as Python bytes.fromhex does. The error gives the position
// of the first bad rune.
func pyFromHex(s string) ([]byte, error) {
	// Step 1: reject any rune that is not ASCII.
	rs := []rune(s)
	bad := func(i int) error {
		return fmt.Errorf("non-hexadecimal number found in fromhex() arg at position %d", i)
	}
	for i, r := range rs {
		if r > 0x7f {
			return nil, bad(i)
		}
	}
	// Step 2: define the hex digit reader.
	nib := func(i int) (byte, bool) {
		if i >= len(rs) {
			return 0, false
		}
		r := rs[i]
		switch {
		case r >= '0' && r <= '9':
			return byte(r - '0'), true
		case r >= 'a' && r <= 'f':
			return byte(r - 'a' + 10), true
		case r >= 'A' && r <= 'F':
			return byte(r - 'A' + 10), true
		}
		return 0, false
	}
	// Step 3: join digit pairs and skip white space.
	var out []byte
	for i := 0; i < len(rs); {
		if strings.ContainsRune(" \t\n\r\v\f", rs[i]) {
			i++
			continue
		}
		hi, ok := nib(i)
		if !ok {
			return nil, bad(i)
		}
		lo, ok := nib(i + 1)
		if !ok {
			return nil, bad(i + 1)
		}
		out = append(out, hi<<4|lo)
		i += 2
	}
	return out, nil
}

// parseFindMyRaw decodes "findmy_config_raw": whole 130-byte FindMy packets in
// hex.
func parseFindMyRaw(v any) ([]byte, error) {
	s, err := pyStr(v)
	if err != nil {
		return nil, err
	}
	text := strings.TrimPrefix(s, "0x")
	raw, err := pyFromHex(text)
	if err != nil {
		return nil, fmt.Errorf("findmy_config_raw is not a hex string: %s", pyRepr(firstRunes(text, 32)))
	}
	bad := len(raw) == 0 || len(raw)%FindMyPacketSize != 0
	for i := 0; !bad && i < len(raw); i += FindMyPacketSize {
		bad = raw[i+1] != PacketFindMy
	}
	if bad {
		return nil, errors.New("findmy_config_raw must be whole 130-byte FindMy packets ([number][0x2d][128 bytes])")
	}
	return raw, nil
}

// parseLengthPrefixed decodes "length_prefixed_packets". Each entry needs a type
// of 0x80 to 0xFF and a number of 0 to 255.
func parseLengthPrefixed(raw json.RawMessage) ([]LengthPrefixedPacket, error) {
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, errors.New("length_prefixed_packets is not a list")
	}
	var out []LengthPrefixedPacket
	for _, e := range entries {
		typ, number, body, err := lpEntry(decodeAny(e))
		if err != nil {
			return nil, fmt.Errorf("length_prefixed_packets entry is malformed: %s", reprJSON(e))
		}
		outOfRange := typ < LengthPrefixedMinType || typ > 0xFF || number < 0 || number > 0xFF
		if outOfRange {
			return nil, fmt.Errorf("length_prefixed_packets entry is out of range: id %d, number %d", typ, number)
		}
		out = append(out, LengthPrefixedPacket{uint8(number), uint8(typ), body})
	}
	return out, nil
}

// lpEntry gives the type, number and body of one "length_prefixed_packets" entry.
func lpEntry(v any) (typ, number int64, body []byte, err error) {
	m, ok := v.(map[string]any)
	if !ok {
		return 0, 0, nil, errors.New("not an object")
	}
	idV, ok1 := m["id"]
	numV, ok2 := m["number"]
	bodyV, ok3 := m["body"]
	missingKey := !ok1 || !ok2 || !ok3
	if missingKey {
		return 0, 0, nil, errors.New("missing key")
	}
	if typ, err = pyInt(idV); err != nil {
		return
	}
	if number, err = pyInt(numV); err != nil {
		return
	}
	text, err := pyStr(bodyV)
	if err != nil {
		return
	}
	body, err = pyFromHex(cutHexPrefix(strings.TrimSpace(text)))
	return
}

func firstRunes(s string, n int) string {
	rs := []rune(s)
	return string(rs[:min(n, len(rs))])
}

// pyRepr gives s as Python repr() does.
func pyRepr(s string) string {
	// Step 1: select the quote as Python does.
	q := '\''
	if strings.ContainsRune(s, '\'') && !strings.ContainsRune(s, '"') {
		q = '"'
	}
	// Step 2: write each rune, escaped as needed.
	var b strings.Builder
	b.WriteRune(q)
	for _, r := range s {
		switch {
		case r == q || r == '\\':
			b.WriteRune('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x7f && r >= 0x20, r > 0x7f && unicode.IsPrint(r):
			b.WriteRune(r)
		case r < 0x100:
			fmt.Fprintf(&b, `\x%02x`, r)
		case r < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			fmt.Fprintf(&b, `\U%08x`, r)
		}
	}
	b.WriteRune(q)
	return b.String()
}

// pyReprValue gives v like Python repr(), but map keys come out sorted and a
// number keeps its JSON text.
func pyReprValue(v any) string {
	b, _ := json.Marshal(v)
	return reprJSON(b)
}

// reprJSON gives the JSON value raw like Python repr() of the decoded value,
// but a number keeps its JSON text.
func reprJSON(raw []byte) string {
	// Step 1: read the JSON tokens in order.
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var b strings.Builder
	// Step 2: write one value, with its children.
	var walk func() bool
	walk = func() bool {
		t, err := d.Token()
		if err != nil {
			return false
		}
		switch t := t.(type) {
		case json.Delim:
			open, end := "[", ']'
			if t == '{' {
				open, end = "{", '}'
			}
			b.WriteString(open)
			for i := 0; d.More(); i++ {
				if i > 0 {
					b.WriteString(", ")
				}
				if end == '}' {
					k, _ := d.Token()
					b.WriteString(pyRepr(fmt.Sprint(k)) + ": ")
				}
				if !walk() {
					return false
				}
			}
			_, _ = d.Token()
			b.WriteRune(end)
		case string:
			b.WriteString(pyRepr(t))
		case json.Number:
			b.WriteString(t.String())
		case bool:
			b.WriteString(map[bool]string{true: "True", false: "False"}[t])
		case nil:
			b.WriteString("None")
		}
		return true
	}
	// Step 3: write the top value.
	walk()
	return b.String()
}
