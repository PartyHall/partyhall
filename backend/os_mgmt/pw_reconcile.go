package os_mgmt

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/partyhall/partyhall/log"
	"github.com/partyhall/partyhall/models"
)

// Protected by pipewireMu. Names survive hotplug; identities detect new nodes
// even if PipeWire reuses IDs after a restart. Volume is kept for this process.
var audioRecovery struct {
	sourceName       string
	sinkName         string
	sourceIdentity   string
	inputIdentity    string
	outputIdentity   string
	inputVolume      float64
	inputVolumeKnown bool
}

func audioNodeIdentity(objects []models.PipeWireObject, id int) string {
	var cookie uint32
	var serial any
	for _, object := range objects {
		if object.Type == "PipeWire:Interface:Core" {
			cookie = object.Info.Cookie
		}
		if object.ID == id {
			serial = object.Info.Props["object.serial"]
		}
	}

	return fmt.Sprintf("%d/%d/%v", cookie, id, serial)
}

func recoveryDevice(devices []models.PwDevice, name, kind string) (*models.PwDevice, error) {
	if name == "" {
		return nil, fmt.Errorf("waiting for default audio %s", kind)
	}

	for i := range devices {
		if devices[i].Name == name {
			return &devices[i], nil
		}
	}

	return nil, fmt.Errorf("waiting for audio %s %q", kind, name)
}

func matchingKaraokeLinks(previous []models.PwLink, desired []pwConnection) bool {
	existing := make(map[pwConnection]bool)
	for _, link := range previous {
		existing[pwConnection{output: link.OutputPortId, input: link.InputPortId}] = true
	}
	wanted := make(map[pwConnection]bool)
	for _, connection := range desired {
		wanted[connection] = true
		if !existing[connection] {
			return false
		}
	}

	return len(existing) == len(wanted)
}

// ReconcileAudioRouting repairs only the karaoke graph. A nil result means
// there was nothing to change, or a foreground audio operation has priority.
func ReconcileAudioRouting() (*models.PwDevices, error) {
	if !pipewireMu.TryLock() {
		return nil, nil
	}
	defer pipewireMu.Unlock()

	objects, err := dumpPipeWireObjects()
	if err != nil {
		return nil, err
	}
	// Idle checks read topology only, not a wpctl volume for every device.
	devices, err := devicesFromObjects(objects, false)
	if err != nil {
		return nil, err
	}

	for _, metadata := range snapshotAudioDefaults(objects) {
		value, ok := metadata.Value.(map[string]any)
		if !ok {
			continue
		}

		name, _ := value["name"].(string)
		if name == "" {
			continue
		}
		switch metadata.Key {
		case "default.configured.audio.source":
			audioRecovery.sourceName = name
		case "default.configured.audio.sink":
			audioRecovery.sinkName = name
		}
	}
	// Do not switch to a fallback microphone while the configured one is absent.
	if audioRecovery.sourceName == "" && devices.DefaultSource != nil {
		audioRecovery.sourceName = devices.DefaultSource.Name
	}
	if audioRecovery.sinkName == "" && devices.DefaultSink != nil {
		audioRecovery.sinkName = devices.DefaultSink.Name
	}

	source, err := recoveryDevice(devices.Sources, audioRecovery.sourceName, "source")
	if err != nil {
		audioRecovery.sourceIdentity = ""

		return nil, err
	}
	sink, err := recoveryDevice(devices.Sinks, audioRecovery.sinkName, "sink")
	if err != nil {
		return nil, err
	}
	connections, err := karaokeConnections(devices, source, sink, false)
	if err != nil {
		return nil, err
	}

	sourceIdentity := audioNodeIdentity(objects, source.ID)
	inputIdentity := audioNodeIdentity(objects, devices.KaraokeSink.ID)
	outputIdentity := audioNodeIdentity(objects, devices.KaraokeSource.ID)
	initializeSource := sourceIdentity != audioRecovery.sourceIdentity
	initializeInput := inputIdentity != audioRecovery.inputIdentity
	initializeOutput := outputIdentity != audioRecovery.outputIdentity
	if !initializeSource && !initializeInput && !initializeOutput && matchingKaraokeLinks(devices.Links, connections) {
		return nil, nil
	}

	if initializeSource {
		err = GetVolume(source)
		if err != nil {
			return nil, err
		}
	}
	if initializeInput {
		err = GetVolume(&devices.KaraokeSink)
		if err != nil {
			return nil, err
		}
	}

	previousSource := *source
	previousInput := devices.KaraokeSink
	var rollbackLinks func() error
	sourceChanged := false
	inputChanged := false
	rollback := func(cause error) error {
		var sourceErr, inputErr, linksErr error
		if sourceChanged {
			sourceErr = restoreVolume(previousSource)
		}
		if inputChanged {
			inputErr = restoreVolume(previousInput)
		}
		if rollbackLinks != nil {
			linksErr = rollbackLinks()
		}

		return errors.Join(cause, sourceErr, inputErr, linksErr)
	}

	if initializeInput {
		volume := previousInput.Volume
		if audioRecovery.inputVolumeKnown {
			volume = audioRecovery.inputVolume
		}

		// Restore the user's microphone level before reconnecting hardware.
		inputChanged = true
		err = setVolume(&devices.KaraokeSink, volume)
		if err != nil {
			return nil, rollback(err)
		}
	}
	if initializeOutput {
		err = pwCommand("wpctl", "set-mute", fmt.Sprint(devices.KaraokeSource.ID), "0")
		if err != nil {
			return nil, rollback(err)
		}
	}

	rollbackLinks, err = replaceKaraokeLinks(devices.Links, connections)
	if err != nil {
		return nil, rollback(err)
	}
	if initializeSource {
		sourceChanged = true
		err = setVolume(source, 1.0)
		if err != nil {
			return nil, rollback(err)
		}
	}

	devices, err = getDevices()
	if err != nil {
		return nil, rollback(err)
	}

	audioRecovery.sourceIdentity = sourceIdentity
	audioRecovery.inputIdentity = inputIdentity
	audioRecovery.outputIdentity = outputIdentity
	audioRecovery.inputVolume = devices.KaraokeSink.Volume
	audioRecovery.inputVolumeKnown = true

	return devices, nil
}

// Keep the appliance running when audio is unavailable. Repeated failures are
// logged only when their message changes, not on every retry.
func MaintainAudioRouting(ctx context.Context, onChange func(*models.PwDevices)) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	lastError := ""
	for {
		if ctx.Err() != nil {
			return
		}

		devices, err := ReconcileAudioRouting()
		if err != nil {
			if err.Error() != lastError {
				log.LOG.Warnw("Audio routing unavailable; retrying", "err", err)
				lastError = err.Error()
			}
		} else if devices != nil {
			log.LOG.Info("Audio routing restored")
			lastError = ""
			if onChange != nil {
				onChange(devices)
			}
		}

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
