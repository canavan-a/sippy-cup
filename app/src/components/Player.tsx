// Playing a recording (voicemail or a call) in its place in a list.
import React, {useEffect, useRef, useState} from 'react';
import {ActivityIndicator, Pressable, StyleSheet, Text, View} from 'react-native';

import {audio, AudioStatus} from '../audio';
import {usePhone} from '../phone';
import {Theme} from '../theme';
import {Icon, IconName} from './Icon';

export const clock = (ms: number) => {
  const s = Math.max(0, Math.round(ms / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
};

export type Player = ReturnType<typeof usePlayer>;

/** The one recording loaded, if any. Leaving the screen stops it, and so does any call. */
export function usePlayer() {
  const inCall = usePhone().phase !== 'idle';
  const [status, setStatus] = useState<AudioStatus | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  // Which play() is the latest: an earlier one's outcome no longer matters.
  const turn = useRef(0);

  const stop = () => {
    turn.current++;
    audio.stop();
    setStatus(null);
    setLoading(false);
  };

  useEffect(() => stop, []);
  useEffect(() => {
    if (inCall) stop();
  }, [inCall]);

  // Follow the player while something is loaded.
  const loaded = !!status;
  useEffect(() => {
    if (!loaded) return;
    const mine = turn.current;
    const timer = setInterval(() => {
      void audio.status().then(s => {
        if (mine === turn.current) setStatus(s);
      });
    }, 250);
    return () => clearInterval(timer);
  }, [loaded]);

  return {
    status,
    loading,
    error,
    inCall,
    stop,
    setError,
    /** Reports p's failure, if it fails. */
    run: (p: Promise<unknown>) => void p.catch(e => setError(e?.message ?? String(e))),

    async play(url: string, seconds: number, onPlaying?: () => void) {
      if (inCall) return;
      stop();
      const mine = turn.current;
      setError('');
      setLoading(true);
      try {
        await audio.start(url);
        if (mine !== turn.current) return;
        setStatus({position: 0, duration: seconds * 1000, playing: true, ended: false});
        onPlaying?.();
      } catch (e: any) {
        if (mine === turn.current) setError(`Couldn't play it: ${e?.message ?? e}`);
      } finally {
        if (mine === turn.current) setLoading(false);
      }
    },

    /** Pauses or carries on; false if nothing is loaded. */
    toggle(): boolean {
      if (loading) return true;
      if (!status) return false;
      if (status.playing) {
        audio.pause();
        setStatus({...status, playing: false});
      } else {
        if (status.ended) audio.seek(0);
        audio.resume();
        setStatus({...status, playing: true, ended: false, position: status.ended ? 0 : status.position});
      }
      return true;
    },

    seek(ms: number) {
      if (!status) return;
      audio.seek(ms);
      setStatus({...status, position: ms, ended: false});
    },
  };
}

/** Play or pause, where it is, a bar to jump around, how long it is. */
export function PlayerControls({player, seconds, onPlay, t}: {player: Player; seconds: number; onPlay: () => void; t: Theme}) {
  const {status, loading, inCall} = player;
  const duration = status?.duration || seconds * 1000;
  return (
    <View style={seekStyles.controls}>
      <Pressable
        style={[seekStyles.play, {backgroundColor: t.primary, opacity: inCall ? 0.4 : 1}]}
        onPress={() => player.toggle() || onPlay()}
        disabled={inCall}
        accessibilityRole="button"
        accessibilityLabel={status?.playing ? 'Pause' : 'Play'}>
        {loading ? <ActivityIndicator size="small" color={t.primaryText} /> : <Icon name={status?.playing ? 'pause' : 'play'} size={18} color={t.primaryText} />}
      </Pressable>
      <Text style={[seekStyles.clock, {color: t.textMuted}]}>{clock(status?.position ?? 0)}</Text>
      <SeekBar at={status && duration ? status.position / duration : 0} onSeek={share => player.seek(share * duration)} t={t} />
      <Text style={[seekStyles.clock, {color: t.textMuted}]}>{clock(duration)}</Text>
    </View>
  );
}

/** Tap or drag along it to jump. */
function SeekBar({at, onSeek, t}: {at: number; onSeek: (share: number) => void; t: Theme}) {
  const bar = useRef<View>(null);
  const box = useRef({x: 0, w: 0});
  const to = (pageX: number) => {
    const {x, w} = box.current;
    if (w) onSeek(Math.min(1, Math.max(0, (pageX - x) / w)));
  };
  const share = Math.min(1, Math.max(0, at));
  return (
    <View
      ref={bar}
      style={seekStyles.hit}
      accessibilityRole="progressbar"
      onStartShouldSetResponder={() => true}
      onMoveShouldSetResponder={() => true}
      onResponderTerminationRequest={() => false}
      onResponderGrant={e => {
        const {pageX} = e.nativeEvent;
        // Measured on touch: the list scrolls, and the window can resize.
        bar.current?.measureInWindow((x, _y, w) => {
          box.current = {x, w};
          to(pageX);
        });
      }}
      onResponderMove={e => to(e.nativeEvent.pageX)}>
      <View pointerEvents="none" style={[seekStyles.track, {backgroundColor: t.border}]}>
        <View style={[seekStyles.fill, {backgroundColor: t.primary, width: `${share * 100}%`}]} />
      </View>
    </View>
  );
}

export function Action({icon, label, onPress, color, t}: {icon: IconName; label: string; onPress: () => void; color?: string; t: Theme}) {
  return (
    <Pressable style={({pressed}) => [seekStyles.action, pressed && {opacity: 0.6}]} onPress={onPress} accessibilityRole="button" accessibilityLabel={label}>
      <Icon name={icon} size={18} color={color ?? t.text} />
      <Text style={[seekStyles.actionText, {color: color ?? t.textMuted}]}>{label}</Text>
    </Pressable>
  );
}

const seekStyles = StyleSheet.create({
  controls: {flexDirection: 'row', alignItems: 'center', gap: 10},
  play: {width: 40, height: 40, borderRadius: 20, alignItems: 'center', justifyContent: 'center'},
  clock: {fontSize: 12, fontVariant: ['tabular-nums'], minWidth: 30, textAlign: 'center'},
  hit: {flex: 1, height: 32, justifyContent: 'center'},
  track: {height: 4, borderRadius: 2, overflow: 'hidden'},
  fill: {height: 4},
  action: {alignItems: 'center', gap: 4, minWidth: 64, paddingVertical: 6},
  actionText: {fontSize: 11, fontWeight: '600'},
});
