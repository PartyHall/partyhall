package os_mgmt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/partyhall/partyhall/log"
	"github.com/partyhall/partyhall/models"
)

type pwConnection struct {
	output int
	input  int
}

func pwOutput(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}

		return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}

	return output, nil
}

func pwCommand(name string, args ...string) error {
	_, err := pwOutput(name, args...)

	return err
}

func (c pwConnection) connect() error {
	return pwCommand("pw-link", strconv.Itoa(c.output), strconv.Itoa(c.input))
}

func (c pwConnection) disconnect() error {
	return pwCommand("pw-link", "-d", strconv.Itoa(c.output), strconv.Itoa(c.input))
}

func karaokeChannel(channel string) string {
	switch channel {
	case "FL", "RL", "MONO", "AUX0":
		return "FL"
	case "FR", "RR", "AUX1":
		return "FR"
	default:
		return ""
	}
}

func karaokePort(device models.PwDevice, name, direction string) (int, error) {
	for _, port := range device.Ports {
		if port.Name == name && port.Direction == direction && port.ID > 0 {
			return port.ID, nil
		}
	}

	return 0, fmt.Errorf("missing PipeWire port %s:%s (%s)", device.Name, name, direction)
}

func deviceByID(devices []models.PwDevice, id int, kind string) (*models.PwDevice, error) {
	for i := range devices {
		if devices[i].ID == id {
			return &devices[i], nil
		}
	}

	return nil, fmt.Errorf("audio %s %d is unavailable", kind, id)
}

// Validate the complete routing plan before removing any existing link.
// The virtual processing chain only supports two microphone inputs.
func karaokeConnections(devices *models.PwDevices, source, sink *models.PwDevice, warnIgnoredChannels bool) ([]pwConnection, error) {
	connections := []pwConnection{}
	if source == nil || sink == nil {
		return connections, nil
	}

	for _, port := range source.Ports {
		if port.Direction != "out" {
			continue
		}

		channel := karaokeChannel(port.Channel)
		if channel == "" {
			if warnIgnoredChannels {
				log.Warn("Ignoring unsupported microphone channel", "device", source.Name, "channel", port.Channel)
			}

			continue
		}

		input, err := karaokePort(devices.KaraokeSink, "playback_"+channel, "in")
		if err != nil {
			return nil, err
		}
		if port.ID <= 0 {
			return nil, fmt.Errorf("invalid microphone port %s:%s", source.Name, port.Name)
		}

		connections = append(connections, pwConnection{output: port.ID, input: input})
	}

	if len(connections) == 0 {
		return nil, fmt.Errorf("no supported microphone output port on %s", source.Name)
	}

	inputCount := len(connections)
	for _, port := range sink.Ports {
		if port.Direction != "in" || strings.HasPrefix(port.Name, "monitor") {
			continue
		}

		channel := karaokeChannel(port.Channel)
		if channel == "" {
			if warnIgnoredChannels {
				log.Warn("Ignoring unsupported speaker channel", "device", sink.Name, "channel", port.Channel)
			}

			continue
		}

		// Each virtual output already contains the complete microphone mix.
		output, err := karaokePort(devices.KaraokeSource, "capture_"+channel, "out")
		if err != nil {
			return nil, err
		}
		if port.ID <= 0 {
			return nil, fmt.Errorf("invalid speaker port %s:%s", sink.Name, port.Name)
		}

		connections = append(connections, pwConnection{output: output, input: port.ID})
	}

	if len(connections) == inputCount {
		return nil, fmt.Errorf("no supported speaker input port on %s", sink.Name)
	}

	return connections, nil
}

// Keep unchanged links and journal every successful change for rollback.
// Only links touching the karaoke virtual nodes are supplied here.
func replaceKaraokeLinks(previous []models.PwLink, desired []pwConnection) (func() error, error) {
	existing := make(map[pwConnection]bool)
	wanted := make(map[pwConnection]bool)
	for _, link := range previous {
		existing[pwConnection{output: link.OutputPortId, input: link.InputPortId}] = true
	}
	for _, connection := range desired {
		wanted[connection] = true
	}

	var removed, added []pwConnection
	rollback := func() error {
		var failures []error
		for i := len(added) - 1; i >= 0; i-- {
			err := added[i].disconnect()
			if err != nil {
				failures = append(failures, err)
			}
		}
		for _, connection := range removed {
			err := connection.connect()
			if err != nil {
				failures = append(failures, err)
			}
		}

		err := errors.Join(failures...)
		if err != nil {
			return fmt.Errorf("failed to restore karaoke links: %w", err)
		}

		return nil
	}

	for _, link := range previous {
		connection := pwConnection{output: link.OutputPortId, input: link.InputPortId}
		if wanted[connection] {
			continue
		}

		err := pwCommand("pw-link", "-d", strconv.Itoa(link.ID))
		if err != nil {
			return nil, errors.Join(err, rollback())
		}

		removed = append(removed, connection)
	}
	for _, connection := range desired {
		if existing[connection] {
			continue
		}

		err := connection.connect()
		if err != nil {
			return nil, errors.Join(err, rollback())
		}

		added = append(added, connection)
		existing[connection] = true
	}

	return rollback, nil
}

func snapshotAudioDefaults(objects []models.PipeWireObject) []models.PipeWireMetadata {
	defaults := []models.PipeWireMetadata{
		{Key: "default.configured.audio.source"},
		{Key: "default.configured.audio.sink"},
	}
	for _, object := range objects {
		if object.Type != "PipeWire:Interface:Metadata" || object.Props["metadata.name"] != "default" {
			continue
		}

		for _, metadata := range object.Metadata {
			for i := range defaults {
				if metadata.Subject == 0 && metadata.Key == defaults[i].Key {
					defaults[i] = metadata
				}
			}
		}
	}

	return defaults
}

func restoreAudioDefaults(defaults []models.PipeWireMetadata) error {
	var failures []error
	for _, metadata := range defaults {
		var err error
		if metadata.Value == nil {
			err = pwCommand("pw-metadata", "-n", "default", "-d", "0", metadata.Key)
		} else {
			value, ok := metadata.Value.(string)
			if !ok {
				var data []byte
				data, err = json.Marshal(metadata.Value)
				if err != nil {
					failures = append(failures, err)
					continue
				}

				value = string(data)
			}
			err = pwCommand("pw-metadata", "-n", "default", "0", metadata.Key, value, metadata.Type)
		}
		if err != nil {
			failures = append(failures, err)
		}
	}

	err := errors.Join(failures...)
	if err != nil {
		return fmt.Errorf("failed to restore audio defaults: %w", err)
	}

	return nil
}

// SetAudioDevices serializes discovery, routing and default-device changes.
// Restoration is best-effort if hardware disappears during the operation.
func SetAudioDevices(sourceID, sinkID int) (*models.PwDevices, error) {
	pipewireMu.Lock()
	defer pipewireMu.Unlock()

	objects, err := dumpPipeWireObjects()
	if err != nil {
		return nil, err
	}
	previous, err := devicesFromObjects(objects, true)
	if err != nil {
		return nil, err
	}

	// Preserve configured preferences, including absent or disconnected defaults,
	// rather than pinning WirePlumber's current fallback devices on rollback.
	defaults := snapshotAudioDefaults(objects)
	_, err = exec.LookPath("pw-metadata")
	if err != nil {
		return nil, err
	}

	source, err := deviceByID(previous.Sources, sourceID, "source")
	if err != nil {
		return nil, err
	}
	sink, err := deviceByID(previous.Sinks, sinkID, "sink")
	if err != nil {
		return nil, err
	}
	connections, err := karaokeConnections(previous, source, sink, true)
	if err != nil {
		return nil, err
	}

	// A user may reconnect devices before the periodic recovery check runs.
	// Preserve the cached microphone level on a newly created virtual input.
	previousInput := previous.KaraokeSink
	inputChanged := audioRecovery.inputVolumeKnown &&
		audioNodeIdentity(objects, previousInput.ID) != audioRecovery.inputIdentity
	restoreInput := func() error {
		if inputChanged {
			return restoreVolume(previousInput)
		}

		return nil
	}
	if inputChanged {
		err = setVolume(&previous.KaraokeSink, audioRecovery.inputVolume)
		if err != nil {
			return nil, errors.Join(err, restoreInput())
		}
	}

	rollbackLinks, err := replaceKaraokeLinks(previous.Links, connections)
	if err != nil {
		return nil, errors.Join(err, restoreInput())
	}

	previousSource := *source
	sourceVolumeChanged := false
	rollback := func(cause error) error {
		var volumeErr error
		if sourceVolumeChanged {
			volumeErr = restoreVolume(previousSource)
		}

		return errors.Join(cause, volumeErr, restoreAudioDefaults(defaults), rollbackLinks(), restoreInput())
	}

	for _, id := range []int{sourceID, sinkID} {
		err = pwCommand("wpctl", "set-default", strconv.Itoa(id))
		if err != nil {
			return nil, rollback(err)
		}
	}

	// Hardware input stays at unity gain; user volume belongs to Karaoke_Input.
	sourceVolumeChanged = true
	err = setVolume(source, 1.0)
	if err != nil {
		return nil, rollback(err)
	}

	devices, err := getDevices()
	if err != nil {
		return nil, rollback(err)
	}

	audioRecovery.sourceName = source.Name
	audioRecovery.sinkName = sink.Name
	audioRecovery.sourceIdentity = audioNodeIdentity(objects, source.ID)

	return devices, nil
}

func LinkDevice(source, sink *models.PwDevice) error {
	pipewireMu.Lock()
	defer pipewireMu.Unlock()

	devices, err := getDevices()
	if err != nil {
		return err
	}

	// Refresh IDs and ports instead of trusting an old discovery snapshot.
	if source != nil && sink != nil {
		source, err = deviceByID(devices.Sources, source.ID, "source")
		if err != nil {
			return err
		}
		sink, err = deviceByID(devices.Sinks, sink.ID, "sink")
		if err != nil {
			return err
		}
	}

	connections, err := karaokeConnections(devices, source, sink, true)
	if err != nil {
		return err
	}
	rollbackLinks, err := replaceKaraokeLinks(devices.Links, connections)
	if err != nil {
		return err
	}

	if source != nil && sink != nil {
		previousSource := *source
		err = setVolume(source, 1.0)
		if err != nil {
			return errors.Join(err, restoreVolume(previousSource), rollbackLinks())
		}
	}

	return nil
}
