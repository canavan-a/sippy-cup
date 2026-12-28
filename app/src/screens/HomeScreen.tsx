// The main screen, laid out like super-chat's room list: conversations (or
// the call log) newest first, each row with an avatar. Everything you do is
// in the top bar (Texts / Calls / Voicemail / Recordings, the number, Dial, new text, settings): no
// bottom bar, no floating buttons, no dividers.
import React, {useMemo} from 'react';
import {FlatList, Pressable, StyleSheet, Text, useWindowDimensions, View} from 'react-native';

import {Call, ThreadSummary} from '../api';
import CallReadiness from '../components/CallReadiness';
import {Icon, IconName} from '../components/Icon';
import KeypadScreen from './KeypadScreen';
import RecordingList from './RecordingList';
import VoicemailList from './VoicemailList';
import LineSelect from '../components/LineSelect';
import {Wordmark} from '../components/Logo';
import {AppHeader, Avatar, Empty, Notice} from '../components/ui';
import {formatNumber, shortTime} from '../format';
import {ALL, lineName, useSelectedLine} from '../lines';
import {phone} from '../phone';
import {ThreadRef, useStore} from '../store';
import {Theme, useTheme} from '../theme';
import {updates, useUpdates} from '../updates';

export type HomeTab = 'texts' | 'calls' | 'voicemail' | 'recordings' | 'dial';

export default function HomeScreen({
  tab,
  onTab,
  onOpen,
  onContact,
  onNewText,
  onSettings,
}: {
  tab: HomeTab;
  onTab: (t: HomeTab) => void;
  onOpen: (t: ThreadRef) => void;
  onContact: (peer: string, line: string) => void;
  onNewText: () => void;
  onSettings: () => void;
}): React.JSX.Element {
  const t = useTheme();
  const styles = useMemo(() => makeStyles(t), [t]);
  const lines = useStore(s => s.lines);
  const connected = useStore(s => s.connected);
  const allThreads = useStore(s => s.threads);
  const allCalls = useStore(s => s.calls);
  const allVoicemails = useStore(s => s.voicemails);
  const allRecordings = useStore(s => s.recordings);
  const contacts = useStore(s => s.contacts);
  const selected = useSelectedLine();
  const update = useUpdates();
  const many = lines.length > 1;
  const {width} = useWindowDimensions();
  // Room for words next to the top bar's icons.
  const roomy = width >= 440;

  const threads = selected === ALL ? allThreads : allThreads.filter(th => th.line === selected);
  const calls = selected === ALL ? allCalls : allCalls.filter(c => c.line === selected);
  const voicemails = selected === ALL ? allVoicemails : allVoicemails.filter(v => v.line === selected);
  const recordings = selected === ALL ? allRecordings : allRecordings.filter(r => r.line === selected);
  const unreadTexts = threads.reduce((n, th) => n + th.unread, 0);

  // The lines in view that aren't up.
  const down = lines.filter(l => (selected === ALL || l.id === selected) && l.status !== 'registered');

  return (
    <View style={styles.root}>
      {/* The top bar: the logo, the number centered, new text and settings.
          Texts, Calls and Dial are simple icons along the bottom. */}
      <AppHeader
        title={<Wordmark height={roomy ? 26 : 22} />}
        center={<LineSelect />}
        actions={[
          {icon: 'plus', label: 'New text', onPress: onNewText},
          {icon: 'gear', label: 'Settings', onPress: onSettings},
        ]}
      />
      {update.available && update.latest ? (
        <Notice
          kind="muted"
          text={update.busy || update.status?.startsWith('Download') ? update.status ?? '' : `sippy v${update.latest.version} is out.`}
          action={
            update.busy ? null : (
              <Pressable onPress={() => void updates.install()} accessibilityRole="button" hitSlop={8}>
                <Text style={styles.noticeAction}>Update</Text>
              </Pressable>
            )
          }
        />
      ) : null}
      {!connected ? <Notice kind="danger" text="Can't reach the server. Reconnecting…" /> : null}
      {connected && down.length ? (
        <Notice
          text={
            down.length === lines.length || !many
              ? "Not connected to VoIP.ms, so calls and texts can't go out or come in right now."
              : `${down.map(l => l.name || formatNumber(l.id)).join(', ')} ${down.length > 1 ? "aren't" : "isn't"} connected to VoIP.ms right now.`
          }
        />
      ) : null}


      {tab === 'calls' || tab === 'dial' ? <CallReadiness compact /> : null}

      {tab === 'dial' ? (
        <KeypadScreen />
      ) : tab === 'voicemail' ? (
        <VoicemailList voicemails={voicemails} lineLabel={line => (many && selected === ALL ? lineName(lines, line) : '')} onText={onOpen} />
      ) : tab === 'recordings' ? (
        <RecordingList recordings={recordings} lineLabel={line => (many && selected === ALL ? lineName(lines, line) : '')} onText={onOpen} />
      ) : tab === 'texts' ? (
        <FlatList
          data={threads}
          keyExtractor={th => th.line + th.peer}
          contentContainerStyle={threads.length ? styles.listContent : styles.emptyContent}
          ListEmptyComponent={<Empty title="No texts yet" text="Text one of your numbers from a phone, or tap + to start one." />}
          renderItem={({item}) => (
            <ThreadRow th={item} name={contacts[item.peer]} styles={styles} lineLabel={many && selected === ALL ? lineName(lines, item.line) : ''} onPress={() => onOpen(item)} />
          )}
        />
      ) : (
        <FlatList
          data={calls}
          keyExtractor={c => c.id}
          contentContainerStyle={calls.length ? styles.listContent : styles.emptyContent}
          ListEmptyComponent={<Empty title="No calls yet" text="Calls to and from your numbers show up here." />}
          renderItem={({item}) => (
            <CallRow
              c={item}
              name={contacts[item.peer]}
              styles={styles}
              t={t}
             
              lineLabel={many && selected === ALL ? lineName(lines, item.line) : ''}
              onPress={() => onContact(item.peer, item.line)}
              onText={() => item.peer.startsWith('+') && onOpen({line: item.line, peer: item.peer})}
            />
          )}
        />
      )}

      {/* Along the bottom: five plain icons. */}
      <View style={styles.bottom} accessibilityRole="tablist">
        {(
          [
            ['texts', 'message', 'Texts', unreadTexts > 0],
            ['calls', 'phone', 'Calls', false],
            ['voicemail', 'voicemail', 'Voicemail', voicemails.some(v => !v.readAt)],
            ['recordings', 'record', 'Recordings', false],
            ['dial', 'keypad', 'Dial', false],
          ] as const
        ).map(([k, icon, label, dot]) => {
          const on = tab === k;
          return (
            <Pressable
              key={k}
              onPress={() => onTab(k)}
              style={({pressed}) => [styles.bottomItem, pressed && {opacity: 0.6}]}
              accessibilityRole="tab"
              accessibilityLabel={label}
              accessibilityState={{selected: on}}
              hitSlop={6}>
              <Icon name={icon} size={24} color={on ? t.text : t.textMuted} />
              {dot ? <View style={styles.bottomDot} /> : null}
            </Pressable>
          );
        })}
      </View>
    </View>
  );
}

type Styles = ReturnType<typeof makeStyles>;

function ThreadRow({th, styles, lineLabel, onPress, name}: {th: ThreadSummary; styles: Styles; lineLabel: string; onPress: () => void; name?: string}) {
  const unread = th.unread > 0;
  const preview = (th.direction === 'out' ? 'You: ' : '') + (th.body || 'Picture');
  return (
    <Pressable style={({pressed}) => [styles.row, unread && styles.rowUnread, pressed && styles.rowPressed]} onPress={onPress}>
      <Avatar peer={th.peer} />
      <View style={styles.rowBody}>
        <View style={styles.rowTop}>
          <Text style={[styles.rowTitle, unread && styles.rowTitleUnread]} numberOfLines={1}>
            {name ?? formatNumber(th.peer)}
            {name ? <Text style={styles.rowNumber}>  {formatNumber(th.peer)}</Text> : null}
          </Text>
          <Text style={[styles.rowTime, unread && styles.rowTimeUnread]}>{shortTime(th.createdAt)}</Text>
        </View>
        <View style={styles.rowBottom}>
          <Text style={[styles.rowPreview, unread && styles.rowPreviewUnread]} numberOfLines={1}>
            {lineLabel ? <Text style={styles.lineTag}>{lineLabel} · </Text> : null}
            {preview}
          </Text>
          {unread ? (
            <View style={styles.badge}>
              <Text style={styles.badgeText}>{th.unread > 99 ? '99+' : th.unread}</Text>
            </View>
          ) : th.status === 'failed' ? (
            <Text style={styles.failed}>Not sent</Text>
          ) : null}
        </View>
      </View>
    </Pressable>
  );
}

function CallRow({c, styles, t, lineLabel, onPress, onText, name}: {c: Call; styles: Styles; t: Theme; lineLabel: string; name?: string; onPress: () => void; onText: () => void}) {
  const bad = c.status === 'missed' || c.status === 'failed';
  const icon: IconName = c.status === 'missed' ? 'phone-missed' : c.direction === 'in' ? 'phone-in' : 'phone-out';
  return (
    <Pressable style={({pressed}) => [styles.row, pressed && styles.rowPressed]} onPress={onPress} accessibilityHint="Opens the contact">
      <Avatar peer={c.peer} />
      <View style={styles.rowBody}>
        <View style={styles.rowTop}>
          <Text style={[styles.rowTitle, bad && {color: t.danger}]} numberOfLines={1}>
            {c.peer === 'anonymous' ? 'Unknown caller' : name ?? formatNumber(c.peer)}
            {name && c.peer !== 'anonymous' ? <Text style={styles.rowNumber}>  {formatNumber(c.peer)}</Text> : null}
          </Text>
          <Text style={styles.rowTime}>{shortTime(c.startedAt)}</Text>
        </View>
        <View style={styles.rowBottom}>
          <Icon name={icon} size={13} color={bad ? t.danger : t.textMuted} />
          <Text style={styles.rowPreview} numberOfLines={1}>
            {lineLabel ? <Text style={styles.lineTag}>{lineLabel} · </Text> : null}
            {describe(c)}
          </Text>
        </View>
      </View>
      {c.peer.startsWith('+') ? (
        <Pressable onPress={onText} hitSlop={8} style={styles.rowAction} accessibilityLabel="Text">
          <Icon name="message" size={18} color={t.textMuted} />
        </Pressable>
      ) : null}
    </Pressable>
  );
}

export function describe(c: Call): string {
  const dir = c.direction === 'in' ? 'Incoming' : 'Outgoing';
  switch (c.status) {
    case 'missed':
      return c.reason === 'no app was open' ? 'Missed · no app was open' : 'Missed';
    case 'declined':
      return 'Declined';
    case 'failed':
      return `${dir} · ${c.reason ?? 'failed'}`;
    case 'ringing':
      return 'Ringing…';
    case 'dialing':
      return 'Calling…';
    case 'active':
      return 'On the call now';
  }
  if (c.answeredAt && c.endedAt) {
    const s = Math.round((Date.parse(c.endedAt) - Date.parse(c.answeredAt)) / 1000);
    return `${dir} · ${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
  }
  return c.direction === 'out' ? 'Outgoing · no answer' : dir;
}

function makeStyles(t: Theme) {
  return StyleSheet.create({
    root: {flex: 1},
    bottom: {flexDirection: 'row', justifyContent: 'space-evenly', alignItems: 'center', height: 56, width: '100%', maxWidth: 520, alignSelf: 'center'},
    bottomItem: {width: 64, height: 44, alignItems: 'center', justifyContent: 'center'},
    bottomDot: {position: 'absolute', top: 8, right: 18, width: 7, height: 7, borderRadius: 4, backgroundColor: t.primary},
    // Texts / Calls: two quiet icon buttons, the current one on a soft fill.
    listContent: {paddingBottom: 24},
    emptyContent: {flexGrow: 1},
    row: {paddingHorizontal: 16, paddingVertical: 11, flexDirection: 'row', alignItems: 'center', gap: 12},
    rowUnread: {backgroundColor: t.surface},
    rowPressed: {backgroundColor: t.surfaceAlt},
    rowBody: {flex: 1, minWidth: 0},
    rowTop: {flexDirection: 'row', alignItems: 'baseline', gap: 8},
    rowTitle: {flex: 1, fontSize: 15, fontWeight: '500', color: t.text},
    rowTitleUnread: {fontWeight: '800'},
    rowTime: {fontSize: 11, color: t.textMuted},
    rowTimeUnread: {color: t.primary, fontWeight: '700'},
    rowBottom: {flexDirection: 'row', alignItems: 'center', gap: 6, marginTop: 3},
    rowPreview: {flex: 1, fontSize: 13, color: t.textMuted},
    rowPreviewUnread: {color: t.text, fontWeight: '600'},
    rowNumber: {color: t.textMuted, fontWeight: '400', fontSize: 14},
    lineTag: {fontWeight: '600', color: t.textMuted},
    rowAction: {width: 36, height: 36, alignItems: 'center', justifyContent: 'center'},
    noticeAction: {color: t.primary, fontSize: 13, fontWeight: '800'},
    failed: {fontSize: 11, color: t.danger, fontWeight: '700'},
    badge: {minWidth: 20, height: 20, paddingHorizontal: 6, borderRadius: 10, backgroundColor: t.primary, alignItems: 'center', justifyContent: 'center'},
    badgeText: {fontSize: 11, fontWeight: '800', color: t.primaryText},
  });
}
