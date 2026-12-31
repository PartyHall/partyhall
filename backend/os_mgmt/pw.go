package os_mgmt

/**
	THE WHOLE PIPEWIRE PACKAGE IS A CLAUDE.AI RADIOACTIVE ZONE
	WHILE NOT FULLY AI-GENERATED IT HAS A LOT
	BECAUSE I HAVE NO CLUE ABOUT HOW PIPEWIRE WORKS
	EVEN AFTER SPENDING 5+ HOURS ON IT

	THIS SHOULD BE REFACTORED SOME TIME IN THE FUTURE
	MAYBE
	IF IT BREAKS
	I DONT WANT TO DEAL WITH THIS ANYMORE
**/

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/partyhall/partyhall/models"
)

// Serialize PartyHall's audio operations, including snapshots and rollback.
var pipewireMu sync.Mutex

/**
 * The Pipewire module relies on a specially
 * crafted Pipewire config that creates a virtual
 * device that does the following:
 * - Mix the microphone inputs and limit the mix
 * - Send the same processed mix to both output channels
 * The go code should only link the device to this virtual one properly
 * And everything will be handled by Pipewire / Wireplumber
 */

/**
 * Theorically to do this properly
 * we should interact with the pipewire C api
 * instead of using command and register
 * PartyHall as a client but meh, too much work for now
 **/

// Side note, the current PW config only support two channels
// thus two microphones
// Thats something we might change later so that
// people with more input can enjoy this feature too

func GetVolume(d *models.PwDevice) error {
	output, err := pwOutput("wpctl", "get-volume", strconv.Itoa(d.ID))
	if err != nil {
		return err
	}

	volumeStr := strings.TrimSpace(string(output))
	parts := strings.Fields(volumeStr)
	if len(parts) < 2 {
		return fmt.Errorf("unexpected volume format: %s", volumeStr)
	}

	volume, err := strconv.ParseFloat(parts[1], 64)
	if err != nil {
		return fmt.Errorf("failed to parse volume: %v", err)
	}

	d.Volume = volume

	return nil
}

/**
 * Devices should also have the different ports they have
 * so that the link method can work
 *
 * Note: Yeah we iterate quite a bit on the list of PipewireObjects
 * but meh
 */
func GetDevices() (*models.PwDevices, error) {
	pipewireMu.Lock()
	defer pipewireMu.Unlock()

	return getDevices()
}

func getDevices() (*models.PwDevices, error) {
	objects, err := dumpPipeWireObjects()
	if err != nil {
		return nil, err
	}

	return devicesFromObjects(objects, true)
}

func dumpPipeWireObjects() ([]models.PipeWireObject, error) {
	output, err := pwOutput("pw-dump")
	if err != nil {
		return nil, err
	}

	var objects []models.PipeWireObject
	err = json.Unmarshal(output, &objects)
	if err != nil {
		return nil, err
	}

	return objects, nil
}

func devicesFromObjects(objects []models.PipeWireObject, withVolumes bool) (*models.PwDevices, error) {
	portsByNode := findPortsByNode(objects)

	defaultSink, defaultSource := findDefaults(objects)

	var karaokeSourceDevice *models.PwDevice = nil
	var karaokeSinkDevice *models.PwDevice = nil

	var defaultSourceDevice *models.PwDevice = nil
	var defaultSinkDevice *models.PwDevice = nil

	sources := []models.PwDevice{}
	sinks := []models.PwDevice{}
	for _, obj := range objects {
		props := obj.Info.Props
		if props == nil {
			continue
		}

		class, ok := props["media.class"].(string)
		if !ok || (class != "Audio/Source" && class != "Audio/Sink") {
			continue
		}

		name, _ := props["node.name"].(string)
		description, _ := props["node.description"].(string)

		ports := portsByNode[obj.ID]
		if ports == nil {
			ports = []models.PwPort{}
		}

		device := models.PwDevice{
			ID:          obj.ID,
			Name:        name,
			Description: description,
			Class:       class,
			Ports:       ports,
		}

		if withVolumes {
			err := GetVolume(&device)
			if err != nil {
				return nil, err
			}
		}

		if device.Name == "Karaoke_Output" {
			karaokeSourceDevice = &device
		} else if device.Name == "Karaoke_Input" {
			karaokeSinkDevice = &device
		} else if class == "Audio/Source" {
			if name == defaultSource {
				defaultSourceDevice = &device
			}

			sources = append(sources, device)
		} else if class == "Audio/Sink" {
			if name == defaultSink {
				defaultSinkDevice = &device
			}

			sinks = append(sinks, device)
		}
	}

	if karaokeSinkDevice == nil || karaokeSourceDevice == nil {
		return nil, errors.New("PipeWire karaoke input/output interfaces are unavailable")
	}

	links := findLinks(
		objects,
		karaokeSinkDevice.ID,
		karaokeSourceDevice.ID,
	)

	return &models.PwDevices{
		KaraokeSource: *karaokeSourceDevice,
		KaraokeSink:   *karaokeSinkDevice,
		DefaultSource: defaultSourceDevice,
		DefaultSink:   defaultSinkDevice,
		Sources:       sources,
		Sinks:         sinks,
		Links:         links,
	}, nil
}

func SetVolume(d *models.PwDevice, vol float64) error {
	pipewireMu.Lock()
	defer pipewireMu.Unlock()

	previous := *d
	err := GetVolume(&previous)
	if err != nil {
		return err
	}

	err = setVolume(d, vol)
	if err != nil {
		return errors.Join(err, restoreVolume(previous))
	}
	err = GetVolume(d)
	if err != nil {
		return errors.Join(err, restoreVolume(previous))
	}

	return nil
}

func setVolume(d *models.PwDevice, vol float64) error {
	id := strconv.Itoa(d.ID)
	err := pwCommand(
		"wpctl",
		"set-volume",
		id,
		strconv.FormatFloat(vol, 'f', -1, 64),
	)
	if err != nil {
		return err
	}

	d.Volume = vol

	// Set the requested level before unmuting, including when that level is zero.
	err = pwCommand("wpctl", "set-mute", id, "0")
	if err != nil {
		return err
	}

	return nil
}

func restoreVolume(previous models.PwDevice) error {
	id := strconv.Itoa(previous.ID)
	volumeErr := pwCommand("wpctl", "set-volume", id, strconv.FormatFloat(previous.Volume, 'f', -1, 64))
	// Never restore a muted state, even if restoring the volume fails.
	unmuteErr := pwCommand("wpctl", "set-mute", id, "0")

	err := errors.Join(volumeErr, unmuteErr)
	if err != nil {
		return fmt.Errorf("failed to restore volume or unmute device %d: %w", previous.ID, err)
	}

	return nil
}

func SetAudioDeviceVolume(deviceID, volume int) (*models.PwDevices, error) {
	pipewireMu.Lock()
	defer pipewireMu.Unlock()

	if volume < 0 || volume > 100 {
		return nil, errors.New("audio volume must be between 0 and 100")
	}

	devices, err := getDevices()
	if err != nil {
		return nil, err
	}

	var device *models.PwDevice
	if devices.DefaultSink != nil && devices.DefaultSink.ID == deviceID {
		device = devices.DefaultSink
	} else if devices.KaraokeSink.ID == deviceID {
		device = &devices.KaraokeSink
	} else {
		return nil, errors.New("the requested device is not the default output or karaoke input")
	}

	previous := *device
	err = setVolume(device, float64(volume)/100)
	if err != nil {
		return nil, errors.Join(err, restoreVolume(previous))
	}

	devices, err = getDevices()
	if err != nil {
		return nil, errors.Join(err, restoreVolume(previous))
	}

	if deviceID == devices.KaraokeSink.ID {
		audioRecovery.inputVolume = devices.KaraokeSink.Volume
		audioRecovery.inputVolumeKnown = true
	}

	return devices, nil
}
