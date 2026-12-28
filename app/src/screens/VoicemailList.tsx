// The Voicemail tab: messages newest first. Tapping one opens it in place
// and plays it, with a bar to jump around and what you can do about it.
import React, {useMemo, useState} from 'react';
import {FlatList, Pressable, StyleSheet, Text, View} from 'react-native';

import {Voicemail} from '../api';
import {Action, clock, PlayerControls, usePlayer} from '../components/Player';
import {Avatar, Empty, Sheet, SheetRow} from '../components/ui';
import {formatNumber, shortTime} from '../format';
import {phone} from '../phone';
import {store, ThreadRef, useStore} from '../store';
import {Theme, useTheme} from '../theme';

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
  const [openId, setOpenId] = useState<string | null>(null);
  const [deleting, setDeleting] = useState<Voicemail | null>(null);
  const player = usePlayer();
  const {stop, run, error, status, loading} = player;

  const play = (v: Voicemail) => {
    if (v.hasAudio) void player.play(store.voicemailUrl(v.id), v.seconds, () => !v.readAt && run(store.readVoicemail(v.id, true)));
  };

  const open = (v: Voicemail) => {
    stop();
    player.setError('');
    if (openId === v.id) {
      setOpenId(null);
      return;
    }
    setOpenId(v.id);
    play(v);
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
                    <PlayerControls player={player} seconds={v.seconds} onPlay={() => play(v)} t={t} />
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
    error: {fontSize: 13, color: t.danger},
    actions: {flexDirection: 'row', justifyContent: 'space-around'},
  });
}
