// The Voicemail tab: messages newest first. Tapping one opens it in place
// and plays it, with a bar to jump around and what you can do about it.
import React, {useEffect, useMemo, useRef, useState} from 'react';
import {ActivityIndicator, FlatList, Pressable, StyleSheet, Text, View} from 'react-native';

import {Voicemail} from '../api';
import {audio, AudioStatus} from '../audio';
import {Icon, IconName} from '../components/Icon';
import {Avatar, Empty, Sheet, SheetRow} from '../components/ui';
import {formatNumber, shortTime} from '../format';
import {phone, usePhone} from '../phone';
import {store, ThreadRef, useStore} from '../store';
import {Theme, useTheme} from '../theme';

const clock = (ms: number) => {
  const s = Math.max(0, Math.round(ms / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
};

export default function VoicemailList({voicemails, lineLabel, onText}: {
  voicemails: Voicemail[];
  /** Which of our numbers it was left on ('' when that's obvious). */
  lineLabel: (line: string) => string;
  onText: (t: ThreadRef) => void;
}): React.JSX.Element {
  const t = useTheme();
  const styles = useMemo(() => makeStyles(t), [t]);
  const on = useStore(s => s.voicemailOn);
  const contacts = useStore(s => s.contacts);
  const inCall = usePhone().phase !== 'idle';
  const [openId, setOpenId] = useState<string | null>(null);
  const [status, setStatus] = useState<AudioStatus | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [deleting, setDeleting] = useState<Voicemail | null>(null);
  // Which start() is the latest: an earlier one's outcome no longer matters.
  const turn = useRef(0);

  const stop = () => {
    turn.current++;
    audio.stop();
    setStatus(null);
    setLoading(false);
  };

  // Leaving the tab stops it, and so does any call.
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
  }, [loaded, openId]);

  const run = (p: Promise<unknown>) => void p.catch(e => setError(e?.message ?? String(e)));

  const play = async (v: Voicemail) => {
    if (!v.hasAudio || inCall) return;
    stop();
    const mine = turn.current;
    setError('');
    setLoading(true);
    try {
      await audio.start(store.voicemailUrl(v.id));
      if (mine !== turn.current) return;
      setStatus({position: 0, duration: v.seconds * 1000, playing: true, ended: false});
      if (!v.readAt) run(store.readVoicemail(v.id, true));
    } catch (e: any) {
      if (mine === turn.current) setError(`Couldn't play it: ${e?.message ?? e}`);
    } finally {
      if (mine === turn.current) setLoading(false);
    }
  };

  const toggle = (v: Voicemail) => {
    if (loading) return;
    if (!status) void play(v);
    else if (status.playing) {
      audio.pause();
      setStatus({...status, playing: false});
    } else {
      if (status.ended) audio.seek(0);
      audio.resume();
      setStatus({...status, playing: true, ended: false, position: status.ended ? 0 : status.position});
    }
  };

  const seek = (ms: number) => {
    if (!status) return;
    audio.seek(ms);
    setStatus({...status, position: ms, ended: false});
  };

  const open = (v: Voicemail) => {
    stop();
    setError('');
    if (openId === v.id) {
      setOpenId(null);
      return;
    }
    setOpenId(v.id);
    void play(v);
  };

  const who = (v: Voicemail) => contacts[v.peer] ?? (v.peer === 'anonymous' ? 'Unknown caller' : v.name || formatNumber(v.peer));

  return (
    <>
      <FlatList
        data={voicemails}
        keyExtractor={v => v.id}
        extraData={[openId, status, loading, error]}
        contentContainerStyle={voicemails.length ? styles.listContent : styles.emptyContent}
        ListEmptyComponent={
          on ? (
            <Empty title="No voicemail" text="Messages callers leave show up here within a minute or so." />
          ) : (
            <Empty title="Voicemail isn't set up" text="At VoIP.ms, point your number's No Answer, Busy and Unreachable failovers at a voicemail box. The server also needs the VoIP.ms API." />
          )
        }
        renderItem={({item: v}) => {
          const unread = !v.readAt;
          const isOpen = openId === v.id;
          const label = lineLabel(v.line);
          const duration = status?.duration || v.seconds * 1000;
          return (
            <View style={[unread && styles.unread, isOpen && styles.open]}>
              <Pressable style={({pressed}) => [styles.row, pressed && styles.pressed]} onPress={() => open(v)} accessibilityRole="button" accessibilityState={{expanded: isOpen}}>
                <Avatar peer={v.peer} />
                <View style={styles.body}>
                  <View style={styles.top}>
                    <Text style={[styles.title, unread && styles.titleUnread]} numberOfLines={1}>
                      {who(v)}
                    </Text>
                    <Text style={[styles.time, unread && styles.timeUnread]}>{shortTime(v.receivedAt)}</Text>
                  </View>
                  <Text style={styles.detail} numberOfLines={1}>
                    {[label, who(v) !== formatNumber(v.peer) && v.peer !== 'anonymous' ? formatNumber(v.peer) : '', clock(v.seconds * 1000)].filter(Boolean).join(' · ')}
                  </Text>
                </View>
                {unread ? <View style={styles.dot} /> : null}
              </Pressable>
              {isOpen ? (
                <View style={styles.player}>
                  {v.hasAudio ? (
                    <View style={styles.controls}>
                      <Pressable style={styles.play} onPress={() => toggle(v)} disabled={inCall} accessibilityRole="button" accessibilityLabel={status?.playing ? 'Pause' : 'Play'}>
                        {loading ? <ActivityIndicator size="small" color={t.primaryText} /> : <Icon name={status?.playing ? 'pause' : 'play'} size={18} color={t.primaryText} />}
                      </Pressable>
                      <Text style={styles.clock}>{clock(status?.position ?? 0)}</Text>
                      <SeekBar at={status && duration ? status.position / duration : 0} onSeek={share => seek(share * duration)} t={t} />
                      <Text style={styles.clock}>{clock(duration)}</Text>
                    </View>
                  ) : (
                    <Text style={styles.detail}>Still getting the recording from VoIP.ms…</Text>
                  )}
                  {error ? <Text style={styles.error}>{error}</Text> : null}
                  <View style={styles.actions}>
                    {v.peer.startsWith('+') ? (
                      <>
                        <Action icon="phone" label="Call" t={t} onPress={() => { stop(); void phone.dial(v.peer, v.line); }} />
                        <Action icon="message" label="Text" t={t} onPress={() => onText({line: v.line, peer: v.peer})} />
                      </>
                    ) : null}
                    <Action icon={unread ? 'check' : 'voicemail'} label={unread ? 'Mark read' : 'Mark new'} t={t} onPress={() => run(store.readVoicemail(v.id, unread))} />
                    <Action icon="trash" label="Delete" t={t} color={t.danger} onPress={() => setDeleting(v)} />
                  </View>
                </View>
              ) : null}
            </View>
          );
        }}
      />
      <Sheet visible={!!deleting} onClose={() => setDeleting(null)} title={deleting ? `Voicemail from ${who(deleting)}` : undefined}>
        <SheetRow
          icon="trash"
          label="Delete"
          detail="For good, here and at VoIP.ms."
          color={t.danger}
          onPress={() => {
            const v = deleting;
            setDeleting(null);
            if (!v) return;
            stop();
            run(store.deleteVoicemail(v.id));
          }}
        />
        <SheetRow icon="close" label="Keep it" onPress={() => setDeleting(null)} />
      </Sheet>
    </>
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

function Action({icon, label, onPress, color, t}: {icon: IconName; label: string; onPress: () => void; color?: string; t: Theme}) {
  return (
    <Pressable style={({pressed}) => [seekStyles.action, pressed && {opacity: 0.6}]} onPress={onPress} accessibilityRole="button" accessibilityLabel={label}>
      <Icon name={icon} size={18} color={color ?? t.text} />
      <Text style={[seekStyles.actionText, {color: color ?? t.textMuted}]}>{label}</Text>
    </Pressable>
  );
}

const seekStyles = StyleSheet.create({
  hit: {flex: 1, height: 32, justifyContent: 'center'},
  track: {height: 4, borderRadius: 2, overflow: 'hidden'},
  fill: {height: 4},
  action: {alignItems: 'center', gap: 4, minWidth: 64, paddingVertical: 6},
  actionText: {fontSize: 11, fontWeight: '600'},
});

function makeStyles(t: Theme) {
  return StyleSheet.create({
    listContent: {paddingBottom: 24},
    emptyContent: {flexGrow: 1},
    unread: {backgroundColor: t.surface},
    open: {backgroundColor: t.surface},
    row: {paddingHorizontal: 16, paddingVertical: 11, flexDirection: 'row', alignItems: 'center', gap: 12},
    pressed: {backgroundColor: t.surfaceAlt},
    body: {flex: 1, minWidth: 0},
    top: {flexDirection: 'row', alignItems: 'baseline', gap: 8},
    title: {flex: 1, fontSize: 15, fontWeight: '500', color: t.text},
    titleUnread: {fontWeight: '800'},
    time: {fontSize: 11, color: t.textMuted},
    timeUnread: {color: t.primary, fontWeight: '700'},
    detail: {fontSize: 13, color: t.textMuted, marginTop: 3},
    dot: {width: 8, height: 8, borderRadius: 4, backgroundColor: t.primary},
    player: {paddingHorizontal: 16, paddingBottom: 12, gap: 8},
    controls: {flexDirection: 'row', alignItems: 'center', gap: 10},
    play: {width: 40, height: 40, borderRadius: 20, alignItems: 'center', justifyContent: 'center', backgroundColor: t.primary},
    clock: {fontSize: 12, color: t.textMuted, fontVariant: ['tabular-nums'], minWidth: 30, textAlign: 'center'},
    error: {fontSize: 13, color: t.danger},
    actions: {flexDirection: 'row', justifyContent: 'space-around'},
  });
}
