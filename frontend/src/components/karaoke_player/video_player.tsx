import { useEffect, useRef } from 'react';
import { PhSongSession } from '@partyhall/sdk';
import { useVocalsSync } from './use_vocals_sync';

type Props = {
    session: PhSongSession;
    isPlaying: boolean;
    volumeInstru: number;
    volumeVocals: number;
    onProgress: (timecode: number) => Promise<void>;
    onEnded: () => Promise<void>;
};

export default function VideoPlayer({ session, isPlaying, volumeInstru, volumeVocals, onProgress, onEnded }: Props) {
    const videoRef = useRef<HTMLVideoElement | null>(null);
    const vocalsRef = useRef<HTMLAudioElement | null>(null);

    useVocalsSync(videoRef, vocalsRef, isPlaying, session.song.has_vocals, session.id);

    useEffect(() => {
        if (!videoRef.current) {
            return;
        }

        videoRef.current.volume = volumeInstru / 100;

        if (vocalsRef.current) {
            vocalsRef.current.volume = volumeVocals / 100;
        }
    }, [volumeInstru, volumeVocals, session.id]);

    return (
        <>
            <video
                src={session.song.getInstrumentalUrl()}
                onEnded={onEnded}
                ref={videoRef}
                onTimeUpdate={async (x: React.SyntheticEvent<HTMLVideoElement>) => {
                    const video = x.target as HTMLVideoElement;
                    await onProgress(Math.floor(video.currentTime));
                }}
            />
            {session.song.has_vocals && <audio preload="auto" src={session.song.getVocalsUrl()} ref={vocalsRef} />}
        </>
    );
}
