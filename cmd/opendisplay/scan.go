package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/cr2007/go-opendisplay/advert"
	"github.com/cr2007/go-opendisplay/transport/ble"
)

var scanCmd = &command{
	name: "scan", args: "[flags]",
	summary:  "List the displays in range.",
	details:  "Ctrl-C ends the scan at once and prints what it found.",
	examples: []string{"opendisplay scan", "opendisplay scan -t 30s", "opendisplay scan -json"},
	flags:    scanFlags,
}

type scanRow struct {
	Name      string   `json:"name"`
	Address   string   `json:"address"`
	RSSI      int16    `json:"rssi"`
	BatteryMV int      `json:"battery_mv,omitempty"`
	TempC     *float64 `json:"temperature_c,omitempty"`
}

func scanFlags(fs *flag.FlagSet) func(context.Context, []string, opener) error {
	dur := fs.Duration("t", 10*time.Second, "scan for `DURATION`")
	asJSON := fs.Bool("json", false, "print JSON")
	return func(ctx context.Context, _ []string, _ opener) error {
		sctx, cancel := context.WithTimeout(ctx, *dur)
		defer cancel()
		st.stage("Scanning")
		seen := map[string]ble.Found{}
		err := ble.Scan(sctx, func(f ble.Found) {
			if _, ok := seen[f.Address]; !ok && st.tty {
				st.println(fmt.Sprintf("Found %s (%s), %d dBm", f.Name, f.Address, f.RSSI))
			}
			seen[f.Address] = f
		})
		st.stage("")
		if err != nil {
			return fmt.Errorf("%w: %w", errBluetooth, err)
		}
		rows := make([]scanRow, 0, len(seen))
		for _, f := range slices.SortedFunc(maps.Values(seen), byRSSI) {
			r := scanRow{Name: f.Name, Address: f.Address, RSSI: f.RSSI}
			if a, err := advert.Parse(f.MSD); err == nil {
				r.BatteryMV, r.TempC = a.BatteryMV, &a.TemperatureC
			}
			rows = append(rows, r)
		}
		if *asJSON {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(rows)
		}
		if len(rows) == 0 {
			fmt.Fprintln(stderr, "No display found. A sleeping display does not answer: press its button.")
			return nil
		}
		w := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tADDRESS\tRSSI\tBATTERY (mV)\tTEMP (C)")
		for _, r := range rows {
			bat, temp := "-", "-"
			if r.BatteryMV > 0 {
				bat = strconv.Itoa(r.BatteryMV)
			}
			if r.TempC != nil {
				temp = strconv.FormatFloat(*r.TempC, 'f', 1, 64)
			}
			fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\n", r.Name, r.Address, r.RSSI, bat, temp)
		}
		return w.Flush()
	}
}
