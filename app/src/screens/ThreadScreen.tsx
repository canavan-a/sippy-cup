import React, {useEffect, useRef, useState} from 'react';
import {FlatList, Image, KeyboardAvoidingView, Linking, Platform, Pressable, StyleSheet, Text, TextInput, View} from 'react-native';

import {Media, Message} from '../api';
import {Icon} from '../components/Icon';
import {phone} from '../phone';
import {Picked, pickPictures} from '../picker';
import {AppHeader, Avatar, Notice} from '../components/ui';
import {formatNumber} from '../format';
import {lineName} from '../lines';
import {store, threadKey, ThreadRef, useContactName, useStore} from '../store';
import {useTheme} from '../theme';
import {useKeyboardHeight} from '../keyboard';

const SEGMENT = 160;
const MAX = 10 * SEGMENT;

/** One conversation. It stays on the line it's on: our texts go out from it. */
export default function ThreadScreen({thread, onBack, onContact}: {thread: ThreadRef; onBack: () => void; onContact: () => void}): React.JSX.Element {
  const t = useTheme();
  const {line, peer} = thread;
  const name = useContactName(peer);
  const messages = useStore(s => s.messages[threadKey(thread)]);
  const lines = useStore(s => s.lines);
  const sip = lines.find(l => l.id === line);
  const [draft, setDraft] = useState('');
  const [pics, setPics] = useState<Picked[]>([]);
  const [error, setError] = useState('');
  const list = useRef<FlatList<Message>>(null);

  useEffect(() => {
    store.open({line, peer}).catch(e => setError(e?.message ?? String(e)));
    return () => {
      void store.open(null);
    };
  }, [line, peer]);

  const canSend = !!draft.trim() || pics.length > 0;

  const send = async () => {
    const body = draft.trim();
    if (!canSend) return;
    const media = pics.map(({type, data}) => ({type, data}));
    setDraft('');
    setPics([]);
    setError('');
    try {
      await store.send({line, peer}, body, media.length ? media : undefined);
    } catch (e: any) {
      setDraft(body);
      setPics(pics);
      setError(e?.message ?? String(e));
    }
  };

  const attach = async () => {
    setError('');
    try {
      const more = await pickPictures(3 - pics.length);
      setPics(p => [...p, ...more].slice(0, 3));
    } catch (e: any) {
      setError(e?.message ?? String(e));
    }
  };

  const parts = Math.max(1, Math.ceil(draft.length / SEGMENT));
  const lineDown = sip?.status !== 'registered';
  const keyboard = useKeyboardHeight();

  return (
    <KeyboardAvoidingView behavior={Platform.OS === 'ios' ? 'padding' : undefined} style={[styles.root, {paddingBottom: keyboard}]}>
      <AppHeader
        onBack={onBack}
        avatar={<Avatar peer={peer} size={32} />}
        title={name ?? formatNumber(peer)}
        onTitlePress={onContact}
        subtitle={[name ? formatNumber(peer) : '', lines.length > 1 ? `on ${lineName(lines, line)}` : ''].filter(Boolean).join(' · ') || undefined}
        actions={[{icon: 'phone', label: 'Call', onPress: () => phone.dial(peer, line)}]}
      />
      <FlatList
        ref={list}
        data={messages ?? []}
        keyExtractor={m => m.id}
        contentContainerStyle={styles.listContent}
        onContentSizeChange={() => list.current?.scrollToEnd({animated: false})}
        onLayout={() => list.current?.scrollToEnd({animated: false})}
        renderItem={({item}) => <Bubble m={item} />}
      />
      {error ? <Text style={[styles.error, {color: t.danger}]}>{error}</Text> : null}
      {lineDown ? <Notice text={`${lines.length > 1 ? lineName(lines, line) : 'Your number'} isn't connected to VoIP.ms, so texts can't go out right now.`} /> : null}
      {pics.length ? (
        <View style={styles.pics}>
          {pics.map((p, i) => (
            <Pressable key={i} onPress={() => setPics(ps => ps.filter((_, j) => j !== i))} accessibilityLabel="Remove picture">
              <Image source={{uri: p.preview}} style={styles.pic} />
              <Text style={[styles.picX, {color: t.primaryText, backgroundColor: t.danger}]}>×</Text>
            </Pressable>
          ))}
        </View>
      ) : null}
      <View style={[styles.composer, {borderTopColor: t.border}]}>
        <Pressable
          accessibilityRole="button"
          accessibilityLabel="Attach a picture"
          onPress={attach}
          disabled={pics.length >= 3}
          style={[styles.attach, {backgroundColor: t.surfaceAlt, opacity: pics.length >= 3 ? 0.4 : 1}]}>
          <Icon name="image" size={18} color={t.text} />
        </Pressable>
        <TextInput
          value={draft}
          onChangeText={setDraft}
          placeholder={pics.length ? 'Add a message' : 'Text message'}
          placeholderTextColor={t.textMuted}
          multiline
          maxLength={MAX}
          style={[styles.input, {color: t.text, backgroundColor: t.surface, borderColor: t.border}]}
        />
        <Pressable
          accessibilityRole="button"
          onPress={send}
          disabled={!canSend}
          accessibilityLabel="Send"
          style={[styles.send, {backgroundColor: canSend ? t.primary : t.surfaceAlt}]}>
          <Icon name="send" size={17} color={canSend ? t.primaryText : t.textMuted} />
        </Pressable>
      </View>
      {draft.length > SEGMENT && !pics.length ? (
        <Text style={[styles.count, {color: t.textMuted}]}>
          {draft.length}/{MAX} · sends as {parts} texts
        </Text>
      ) : null}
    </KeyboardAvoidingView>
  );
}

function Bubble({m}: {m: Message}): React.JSX.Element {
  const t = useTheme();
  const mine = m.direction === 'out';
  const time = new Date(m.createdAt).toLocaleTimeString([], {hour: 'numeric', minute: '2-digit'});
  const status = m.status === 'sending' ? 'Sending…' : m.status === 'failed' ? `Not sent: ${m.error ?? ''}` : time;
  return (
    <View style={[styles.bubbleWrap, {alignItems: mine ? 'flex-end' : 'flex-start'}]}>
      {m.media?.map(md => <Attachment key={md.id} md={md} />)}
      {m.body ? (
        <View style={[styles.bubble, {backgroundColor: mine ? t.bubbleUser : t.bubbleAssistant}]}>
          <Text style={{color: mine ? t.bubbleUserText : t.bubbleAssistantText, fontSize: 16}} selectable>
            {m.body}
          </Text>
        </View>
      ) : null}
      <Text style={[styles.meta, {color: m.status === 'failed' ? t.danger : t.textMuted}]}>{status}</Text>
    </View>
  );
}

function Attachment({md}: {md: Media}): React.JSX.Element {
  const t = useTheme();
  const url = store.mediaUrl(md.id);
  if (md.type.startsWith('image/')) {
    return (
      <Pressable onPress={() => Linking.openURL(url)} accessibilityLabel="Open picture">
        <Image source={{uri: url}} style={styles.photo} resizeMode="cover" />
      </Pressable>
    );
  }
  const kind = md.type.startsWith('video/') ? 'video' : md.type.startsWith('audio/') ? 'audio clip' : 'attachment';
  return (
    <Pressable onPress={() => Linking.openURL(url)} style={[styles.bubble, {backgroundColor: t.surfaceAlt}]}>
      <Text style={{color: t.primary}}>Open {kind} ({Math.ceil(md.size / 1024)} KB)</Text>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  root: {flex: 1},
  photo: {width: 220, height: 220, borderRadius: 14, marginBottom: 4},
  pics: {flexDirection: 'row', gap: 8, paddingHorizontal: 10, paddingTop: 8},
  pic: {width: 64, height: 64, borderRadius: 8},
  picX: {position: 'absolute', top: -6, right: -6, width: 20, height: 20, borderRadius: 10, textAlign: 'center', fontWeight: '700', overflow: 'hidden'},
  attach: {width: 38, height: 38, borderRadius: 19, alignItems: 'center', justifyContent: 'center'},
  listContent: {padding: 12, gap: 6},
  bubbleWrap: {marginVertical: 2},
  bubble: {maxWidth: '80%', borderRadius: 16, paddingHorizontal: 12, paddingVertical: 8},
  meta: {fontSize: 11, marginTop: 2, marginHorizontal: 6},
  error: {paddingHorizontal: 14, paddingVertical: 6, fontSize: 13},
  composer: {flexDirection: 'row', alignItems: 'flex-end', gap: 8, padding: 10, borderTopWidth: StyleSheet.hairlineWidth},
  input: {flex: 1, borderWidth: 1, borderRadius: 18, paddingHorizontal: 14, paddingVertical: 8, fontSize: 16, maxHeight: 140},
  send: {borderRadius: 18, paddingHorizontal: 16, paddingVertical: 10},
  count: {fontSize: 12, textAlign: 'right', paddingHorizontal: 14, paddingBottom: 6},
});
