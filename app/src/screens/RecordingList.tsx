// The Recordings tab: calls you recorded, newest first. Tapping one opens it
// in place and plays it, as with voicemail.
import React, {useMemo, useState} from 'react';
import {FlatList, Pressable, StyleSheet, Text, View} from 'react-native';

import {Recording} from '../api';
import {Action, clock, PlayerControls, usePlayer} from '../components/Player';
import {Avatar, Empty, Sheet, SheetRow} from '../components/ui';
import {formatNumber, shortTime} from '../format';
import {phone} from '../phone';
import {store, ThreadRef, useStore} from '../store';
import {Theme, useTheme} from '../theme';

export default function RecordingList({recordings, lineLabel, onText}: {
  recordings: Recording[];
  /** Which of our numbers the call was on ('' when that's obvious). */
  lineLabel: (line: string) => string;
  onText: (t: ThreadRef) => void;
}): React.JSX.Element {
  const t = useTheme();
  const styles = useMemo(() => makeStyles(t), [t]);
  const contacts = useStore(s => s.contacts);
  const [openId, setOpenId] = useState<string | null>(null);
  const [deleting, setDeleting] = useState<Recording | null>(null);
  const player = usePlayer();

  const play = (r: Recording) => void player.play(store.recordingUrl(r.id), r.seconds);

  const open = (r: Recording) => {
    player.stop();
    player.setError('');
    if (openId === r.id) {
      setOpenId(null);
      return;
    }
    setOpenId(r.id);
    play(r);
  };

  const who = (r: Recording) => contacts[r.peer] ?? (r.peer === 'anonymous' ? 'Unknown caller' : formatNumber(r.peer));

  return (
    <>
      <FlatList
        data={recordings}
        keyExtractor={r => r.id}
        extraData={[openId, player.status, player.loading, player.error]}
        contentContainerStyle={recordings.length ? styles.listContent : styles.emptyContent}
        ListEmptyComponent={
          <Empty title="No recordings" text="Tap Record during a call to keep it here. The other person isn't told, so getting their consent is up to you." />
        }
        renderItem={({item: r}) => {
          const isOpen = openId === r.id;
          return (
            <View style={isOpen && styles.open}>
              <Pressable style={({pressed}) => [styles.row, pressed && styles.pressed]} onPress={() => open(r)} accessibilityRole="button" accessibilityState={{expanded: isOpen}}>
                <Avatar peer={r.peer} />
                <View style={styles.body}>
                  <View style={styles.top}>
                    <Text style={styles.title} numberOfLines={1}>
                      {who(r)}
                    </Text>
                    <Text style={styles.time}>{shortTime(r.startedAt)}</Text>
                  </View>
                  <Text style={styles.detail} numberOfLines={1}>
                    {[lineLabel(r.line), r.direction === 'in' ? 'Incoming' : 'Outgoing', clock(r.seconds * 1000)].filter(Boolean).join(' · ')}
                  </Text>
                </View>
              </Pressable>
              {isOpen ? (
                <View style={styles.player}>
                  <PlayerControls player={player} seconds={r.seconds} onPlay={() => play(r)} t={t} />
                  {player.error ? <Text style={styles.error}>{player.error}</Text> : null}
                  <View style={styles.actions}>
                    {r.peer.startsWith('+') ? (
                      <>
                        <Action icon="phone" label="Call" t={t} onPress={() => { player.stop(); void phone.dial(r.peer, r.line); }} />
                        <Action icon="message" label="Text" t={t} onPress={() => onText({line: r.line, peer: r.peer})} />
                      </>
                    ) : null}
                    <Action icon="trash" label="Delete" t={t} color={t.danger} onPress={() => setDeleting(r)} />
                  </View>
                </View>
              ) : null}
            </View>
          );
        }}
      />
      <Sheet visible={!!deleting} onClose={() => setDeleting(null)} title={deleting ? `Recording with ${who(deleting)}` : undefined}>
        <SheetRow
          icon="trash"
          label="Delete"
          detail="For good, on every device."
          color={t.danger}
          onPress={() => {
            const r = deleting;
            setDeleting(null);
            if (!r) return;
            player.stop();
            player.run(store.deleteRecording(r.id));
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
    open: {backgroundColor: t.surface},
    row: {paddingHorizontal: 16, paddingVertical: 11, flexDirection: 'row', alignItems: 'center', gap: 12},
    pressed: {backgroundColor: t.surfaceAlt},
    body: {flex: 1, minWidth: 0},
    top: {flexDirection: 'row', alignItems: 'baseline', gap: 8},
    title: {flex: 1, fontSize: 15, fontWeight: '500', color: t.text},
    time: {fontSize: 11, color: t.textMuted},
    detail: {fontSize: 13, color: t.textMuted, marginTop: 3},
    player: {paddingHorizontal: 16, paddingBottom: 12, gap: 8},
    error: {fontSize: 13, color: t.danger},
    actions: {flexDirection: 'row', justifyContent: 'space-around'},
  });
}
