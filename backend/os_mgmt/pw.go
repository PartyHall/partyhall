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
	"os/exec"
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
	cmd := exec.Command("wpctl", "get-volume", fmt.Sprintf("%v", d.ID))
	output, err := cmd.Output()
	if err != nil {
		return err
	}

	volumeStr := strings.TrimSpace(string(output))
	parts := strings.Split(volumeStr, " ")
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

	return devicesFromObjects(objects)
}

func dumpPipeWireObjects() ([]models.PipeWireObject, error) {
	cmd := exec.Command("pw-dump")
	output, err := cmd.Output()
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

func devicesFromObjects(objects []models.PipeWireObject) (*models.PwDevices, error) {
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

		err := GetVolume(&device)
		if err != nil {
			return nil, err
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
		return nil, errors.New("pipewire is not setup properly! No KaraokeLoopback interface")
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

	return setVolume(d, vol)
}

func setVolume(d *models.PwDevice, vol float64) error {
	cmd := exec.Command(
		"wpctl",
		"set-volume",
		fmt.Sprintf("%v", d.ID),
		fmt.Sprintf("%v", vol),
	)

	err := cmd.Run()
	if err != nil {
		return err
	}

	d.Volume = vol

	return nil
}
