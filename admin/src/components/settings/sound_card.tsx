import { Alert, Button, Flex, Select, Typography, notification } from 'antd';
import { AudioDevice, AudioDevices } from '@partyhall/sdk/dist/models/audio';
import { useEffect, useState } from 'react';
import Loader from '../loader';
import { SdkError } from '@partyhall/sdk';
import TextSlider from '../text_slider';
import useAsyncEffect from 'use-async-effect';
import { useAuth } from '../../hooks/auth';
import { useTranslation } from 'react-i18next';

function getErrorDescription(error: unknown): string | null {
    const body: unknown = error instanceof SdkError ? error.message : error;
    if (typeof body === 'string' && body.trim()) {
        return body;
    }

    if (!body || typeof body !== 'object') {
        return null;
    }

    const problem = body as {
        extra_data?: { err?: unknown };
        detail?: unknown;
        title?: unknown;
        message?: unknown;
    };
    const description = [problem.extra_data?.err, problem.detail, problem.title, problem.message].find(
        (value) => typeof value === 'string' && value.trim()
    );

    return typeof description === 'string' ? description : null;
}

export default function SoundCard({ mercureDevices }: { mercureDevices: AudioDevices | null }) {
    const { t } = useTranslation();
    const { api } = useAuth();
    const [notif, ctxHolder] = notification.useNotification();

    const [loadingDevices, setLoadingDevices] = useState<boolean>(true);
    const [devices, setDevices] = useState<AudioDevices | null>(null);
    const [loadError, setLoadError] = useState<string | null>(null);

    const [sinkId, setSinkId] = useState<number>(devices?.defaultSink?.id || 0);
    const [sourceId, setSourceId] = useState<number>(devices?.defaultSource?.id || 0);

    const showError = (error: unknown, message: string) => {
        const description = getErrorDescription(error) || t('settings.audio.errors.unknown');
        notif.error({
            key: 'audio-settings-error',
            message,
            description,
        });

        return description;
    };

    const applyDevices = (data: AudioDevices | null) => {
        if (!data) {
            throw new Error(t('settings.audio.errors.unknown'));
        }

        setDevices(data);
        setSinkId(data.defaultSink?.id || 0);
        setSourceId(data.defaultSource?.id || 0);
    };

    const updateDevices = async (source: number, sink: number) => {
        try {
            const data = await api.settings.setAudioDevices(source, sink);
            applyDevices(data);
        } catch (error) {
            showError(error, t('settings.audio.errors.devices'));
        }
    };

    const fetchDevices = async () => {
        setLoadingDevices(true);
        setLoadError(null);

        try {
            const data = await api.settings.getAudioDevices();
            applyDevices(data);
        } catch (error) {
            setLoadError(showError(error, t('settings.audio.errors.load')));
        } finally {
            setLoadingDevices(false);
        }
    };

    useAsyncEffect(async () => {
        await fetchDevices();
    }, []);

    useEffect(() => {
        if (!mercureDevices) {
            return;
        }

        setDevices(mercureDevices);
        setSinkId(mercureDevices.defaultSink?.id || 0);
        setSourceId(mercureDevices.defaultSource?.id || 0);
    }, [mercureDevices]);

    const setDeviceVolume = async (device: AudioDevice | null, volume: number) => {
        if (!device) {
            return;
        }

        try {
            const data = await api.settings.setAudioDeviceVolume(device, volume);
            applyDevices(data);
        } catch (error) {
            showError(error, t('settings.audio.errors.volume'));
        }
    };

    return (
        <>
            {ctxHolder}
            <Loader loading={loadingDevices}>
                {devices && (
                    <Flex vertical gap={8}>
                        <Typography.Title level={4} className="no-margin red">
                            {t('settings.audio.output_device')}
                        </Typography.Title>
                        <Select
                            options={[
                                ...devices.sinks.map((x) => ({
                                    value: x.id,
                                    label: x.description,
                                })),
                            ]}
                            value={sinkId}
                            onChange={(x) => updateDevices(sourceId, x)}
                        />

                        <Typography.Title level={4} className="no-margin red">
                            {t('settings.audio.input_device')}
                        </Typography.Title>
                        <Select
                            options={[
                                ...devices.sources.map((x) => ({
                                    value: x.id,
                                    label: x.description,
                                })),
                            ]}
                            value={sourceId}
                            onChange={(x) => updateDevices(x, sinkId)}
                        />

                        <Typography.Title level={4} className="no-margin red">
                            {t('settings.audio.volume_output')}
                        </Typography.Title>
                        <TextSlider
                            disabled={!devices.defaultSink}
                            value={devices.defaultSink ? devices.defaultSink.volume * 100 : 0}
                            rightText={
                                <Typography.Text className="SongCard__Timecode">
                                    {devices.defaultSink ? Math.round(devices.defaultSink.volume * 100) : 0}%
                                </Typography.Text>
                            }
                            onChange={(x) => setDeviceVolume(devices.defaultSink, x)}
                        />

                        <Typography.Title level={4} className="no-margin red">
                            {t('settings.audio.volume_input')}
                        </Typography.Title>
                        <TextSlider
                            value={devices.karaokeSink.volume * 100}
                            rightText={
                                <Typography.Text className="SongCard__Timecode">
                                    {Math.round(devices.karaokeSink.volume * 100)}%
                                </Typography.Text>
                            }
                            onChange={(x) => setDeviceVolume(devices.karaokeSink, x)}
                        />
                    </Flex>
                )}
                {!devices && loadError && (
                    <Alert
                        type="error"
                        showIcon
                        message={t('settings.audio.errors.load')}
                        description={loadError}
                        action={<Button onClick={fetchDevices}>{t('settings.audio.retry')}</Button>}
                    />
                )}
            </Loader>
        </>
    );
}
