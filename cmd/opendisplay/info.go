package main

import (
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/bits"
	"slices"
	"strings"

	"github.com/cr2007/go-opendisplay/advert"
	"github.com/cr2007/go-opendisplay/config"
	"github.com/cr2007/go-opendisplay/internal/termtext"
	"github.com/cr2007/go-opendisplay/payload"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

var infoCmd = &command{
	name: "info", args: "[flags]",
	summary:  "Show the device, display, power and hardware details.",
	examples: []string{"opendisplay info", "opendisplay info -d AA:BB:CC:DD:EE:FF", "opendisplay info -json"},
	link:     true,
	flags:    infoFlags,
}

var (
	powerModes  = map[int]string{1: "battery", 2: "USB", 3: "solar"}
	ledTypes    = map[int]string{0: "RGB", 1: "single", 2: "red/yellow", 3: "four separate"}
	sensorTypes = map[int]string{1: "temperature", 2: "humidity", 3: "AXP2101", 4: "SHT40", 5: "BQ27220", 6: "nPM1300", 7: "AHT20", 8: "PCF8563"}
	inputTypes  = map[int]string{1: "button", 2: "switch", 3: "ADC ladder"}
)

// typeName gives the name of v in names, or "type v" for an unknown v.
func typeName(names map[int]string, v int) string {
	if s, ok := names[v]; ok {
		return s
	}
	return fmt.Sprintf("type %d", v)
}

type info struct {
	Device struct {
		Name        string `json:"name"`
		Address     string `json:"address"`
		Firmware    string `json:"firmware"`
		FirmwareSHA string `json:"firmware_sha"`
		Encrypted   bool   `json:"encrypted"`
	} `json:"device"`
	Display *displayInfo `json:"display"`
	Power   struct {
		Mode       string `json:"mode"`
		BatteryMAh uint32 `json:"battery_mah,omitempty"`
		BatteryMV  int    `json:"battery_mv,omitempty"`
	} `json:"power"`
	Hardware struct {
		LEDs    []string `json:"leds"`
		Buzzers int      `json:"buzzers"`
		Sensors []string `json:"sensors"`
		Buttons []string `json:"buttons"`
	} `json:"hardware"`
}

type displayInfo struct {
	Width        uint16   `json:"width"`
	Height       uint16   `json:"height"`
	ColorScheme  string   `json:"color_scheme"`
	Rotation     int      `json:"rotation"`
	PanelIC      string   `json:"panel_ic"`
	Partial      string   `json:"partial_update"`
	Transmission []string `json:"transmission_modes"`
}

// buildInfo gives the info report of the display f from its firmware
// version v and its config c. The battery voltage comes from f.MSD.
func buildInfo(f ble.Found, v payload.FirmwareVersion, encrypted bool, c *config.Config) info {
	// Step 1: Fill in the device.
	var in info
	in.Device.Name, in.Device.Address, in.Device.Encrypted = f.Name, f.Address, encrypted
	in.Device.Firmware, in.Device.FirmwareSHA = fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch), termtext.Clean(v.SHA)
	// Step 2: Fill in the first display.
	if len(c.Displays) > 0 {
		d := c.Displays[0]
		in.Display = &displayInfo{Width: d.PixelWidth, Height: d.PixelHeight, ColorScheme: config.ColorScheme(d.ColorScheme).String(),
			PanelIC: fmt.Sprintf("0x%04x", d.PanelICType), Transmission: []string{}}
		in.Display.Rotation, _ = d.RotationDegrees()
		in.Display.Partial = typeName(map[int]string{0: "none", 1: "region", 2: "full frame only"}, int(d.PartialUpdateSupport))
		for bit, name := range map[uint8]string{config.TransmissionStreamingDecompression: "streaming decompression",
			config.TransmissionZip: "zip", config.TransmissionPipeWrite: "pipe write"} {
			if d.TransmissionModes&bit != 0 {
				in.Display.Transmission = append(in.Display.Transmission, name)
			}
		}
		slices.Sort(in.Display.Transmission)
	}
	// Step 3: Fill in the power data.
	in.Power.Mode = typeName(powerModes, int(c.Power.PowerMode))
	in.Power.BatteryMAh = c.Power.BatteryMAh()
	if a, err := advert.Parse(f.MSD); err == nil {
		in.Power.BatteryMV = a.BatteryMV
	}
	// Step 4: Fill in the hardware lists.
	hw := &in.Hardware
	hw.LEDs, hw.Sensors, hw.Buttons, hw.Buzzers = []string{}, []string{}, []string{}, len(c.Buzzers)
	for _, l := range c.LEDs {
		hw.LEDs = append(hw.LEDs, typeName(ledTypes, int(l.LedType)))
	}
	for _, s := range c.Sensors {
		hw.Sensors = append(hw.Sensors, typeName(sensorTypes, int(s.SensorType)))
	}
	for _, b := range c.BinaryInputs {
		for range bits.OnesCount8(b.InputFlags) {
			hw.Buttons = append(hw.Buttons, typeName(inputTypes, int(b.InputType)))
		}
	}
	return in
}

// count gives the number of types and their names without repeats, or "none".
func count(types []string) string {
	if len(types) == 0 {
		return "none"
	}
	var uniq []string
	for _, t := range types {
		if !slices.Contains(uniq, t) {
			uniq = append(uniq, t)
		}
	}
	return fmt.Sprintf("%d (%s)", len(types), strings.Join(uniq, ", "))
}

// printInfo writes in to w as text in four sections.
func printInfo(w io.Writer, in info) {
	section := func(title string, kv ...string) {
		fmt.Fprintln(w, title)
		for i := 0; i < len(kv); i += 2 {
			fmt.Fprintf(w, "  %-15s %s\n", kv[i], kv[i+1])
		}
	}
	// Step 1: Write the device section.
	d := in.Device
	section("Device", "Name", d.Name, "Address", d.Address, "Firmware", d.Firmware+" ("+d.FirmwareSHA+")",
		"Encrypted", map[bool]string{true: "yes", false: "no"}[d.Encrypted])
	fmt.Fprintln(w)
	// Step 2: Write the display section.
	if p := in.Display; p != nil {
		tm := strings.Join(p.Transmission, ", ")
		section("Display", "Size", fmt.Sprintf("%d x %d", p.Width, p.Height), "Color scheme", p.ColorScheme,
			"Rotation", fmt.Sprint(p.Rotation), "Panel IC", p.PanelIC, "Partial update", p.Partial,
			"Transmission", cmp.Or(tm, "none"))
	} else {
		section("Display", "Size", "no display in the config")
	}
	fmt.Fprintln(w)
	// Step 3: Write the power section.
	var bat []string
	if in.Power.BatteryMAh > 0 {
		bat = append(bat, fmt.Sprintf("%d mAh", in.Power.BatteryMAh))
	}
	if in.Power.BatteryMV > 0 {
		bat = append(bat, fmt.Sprintf("%d mV now", in.Power.BatteryMV))
	}
	section("Power", "Mode", in.Power.Mode, "Battery", cmp.Or(strings.Join(bat, ", "), "unknown"))
	fmt.Fprintln(w)
	// Step 4: Write the hardware section.
	hw := in.Hardware
	section("Hardware", "LEDs", count(hw.LEDs), "Buzzers", count(slices.Repeat([]string{"passive"}, hw.Buzzers)),
		"Sensors", count(hw.Sensors), "Buttons", count(hw.Buttons))
}

// infoFlags gives the body of info. It reads the config, the firmware version
// and the advert data on the link and prints them as text or JSON.
func infoFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	asJSON := fs.Bool("json", false, "print JSON (it never holds the key or the Wi-Fi password)")
	return func(ctx context.Context, _ []string, open opener) error {
		l, err := open(ctx)
		if err != nil {
			return err
		}
		dev, f := l.dev, l.f
		c, err := l.config()
		if err != nil {
			return err
		}
		v, err := dev.FirmwareVersion()
		if err != nil {
			return err
		}
		f.MSD, _ = dev.ReadMSD()
		in := buildInfo(f, v, dev.Encrypted(), c)
		st.stage("")
		if *asJSON {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(in)
		}
		printInfo(stdout, in)
		return nil
	}
}
