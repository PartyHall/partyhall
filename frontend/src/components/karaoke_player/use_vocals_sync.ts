import { useEffect } from 'react';

const CORRECTION_THRESHOLD = 0.025;
const MAX_DRIFT = 0.25;
const MAX_PLAYBACK_RATE_ADJUSTMENT = 0.03;
const SYNC_INTERVAL = 250;

type MediaRef = {
    current: HTMLMediaElement | null;
};

/**
 * Keeps the optional vocals track aligned with the instrumental playback.
 * The master media element plays normally; only the vocals track is adjusted.
 */
export function useVocalsSync(
    masterRef: MediaRef,
    vocalsRef: MediaRef,
    isPlaying: boolean,
    hasVocals: boolean,
    sessionId: number
) {
    useEffect(() => {
        const master = masterRef.current;
        const vocals = hasVocals ? vocalsRef.current : null;

        if (!master) {
            return;
        }

        let cancelled = false;

        const pauseVocals = () => {
            if (!vocals) {
                return;
            }

            vocals.pause();
            vocals.playbackRate = 1;
        };

        const playVocals = () => {
            if (!vocals || cancelled || vocals.ended) {
                return;
            }

            if (Math.abs(vocals.currentTime - master.currentTime) > 0.05) {
                vocals.currentTime = master.currentTime;
            }

            vocals.playbackRate = 1;
            void vocals.play().catch(() => {});
        };

        const onMasterPlaying = () => {
            playVocals();
        };

        const onMasterPaused = () => {
            pauseVocals();
        };

        const onMasterSeeked = () => {
            if (!vocals) {
                return;
            }

            vocals.currentTime = master.currentTime;
            vocals.playbackRate = 1;

            if (!master.paused) {
                playVocals();
            }
        };

        const syncVocals = () => {
            if (!vocals || cancelled) {
                return;
            }

            if (master.paused || master.ended) {
                pauseVocals();

                return;
            }

            if (vocals.ended) {
                return;
            }

            if (vocals.paused) {
                playVocals();

                return;
            }

            const drift = vocals.currentTime - master.currentTime;

            if (Math.abs(drift) > MAX_DRIFT) {
                vocals.currentTime = master.currentTime;
                vocals.playbackRate = 1;

                return;
            }

            if (Math.abs(drift) > CORRECTION_THRESHOLD) {
                const adjustment = Math.max(
                    -MAX_PLAYBACK_RATE_ADJUSTMENT,
                    Math.min(MAX_PLAYBACK_RATE_ADJUSTMENT, -drift * 0.2)
                );

                vocals.playbackRate = 1 + adjustment;
            } else if (vocals.playbackRate !== 1) {
                vocals.playbackRate = 1;
            }
        };

        master.addEventListener('playing', onMasterPlaying);
        master.addEventListener('pause', onMasterPaused);
        master.addEventListener('ended', onMasterPaused);
        master.addEventListener('waiting', onMasterPaused);
        master.addEventListener('seeked', onMasterSeeked);

        const intervalId = window.setInterval(syncVocals, SYNC_INTERVAL);

        if (isPlaying) {
            void master.play().catch(() => {});
        } else {
            master.pause();
            pauseVocals();
        }

        return () => {
            cancelled = true;
            window.clearInterval(intervalId);
            master.removeEventListener('playing', onMasterPlaying);
            master.removeEventListener('pause', onMasterPaused);
            master.removeEventListener('ended', onMasterPaused);
            master.removeEventListener('waiting', onMasterPaused);
            master.removeEventListener('seeked', onMasterSeeked);
            pauseVocals();
        };
    }, [isPlaying, hasVocals, sessionId]);
}
