package telemetry

import (
	"testing"

	"github.com/nawaznotnatty/cyberdeck/internal/providers"
)

func TestParseReadOnlyBridgeJSON(t *testing.T) {
	t.Parallel()

	lhm := []byte(`{
		"Text": "Computer",
		"Children": [
			{
				"Text": "CPU Package",
				"Children": [
					{"Text": "Core Max", "Value": "67.5 °C"}
				]
			},
			{
				"Text": "GPU Core",
				"Children": [
					{"Text": "Temperature", "Value": "54.0 °C"},
					{"Text": "Fan #1", "Value": "1420 RPM"}
				]
			}
		]
	}`)
	var out providers.TelemetryData
	parseReadOnlyBridgeJSON(lhm, &out)
	if out.CPUTempC != 67.5 || out.GPUTempC != 54.0 || out.FanRPM != 1420 {
		t.Fatalf("unexpected LHM parsed readings: %+v", out)
	}

	hwinfo := []byte(`{"cpuTempC": 71.2, "gpuTempC": 62.0, "fanRpm": 1800}`)
	var out2 providers.TelemetryData
	parseReadOnlyBridgeJSON(hwinfo, &out2)
	if out2.CPUTempC != 71.2 || out2.GPUTempC != 62.0 || out2.FanRPM != 1800 {
		t.Fatalf("unexpected HWiNFO parsed readings: %+v", out2)
	}
}
