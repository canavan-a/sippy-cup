import React, {useEffect, useRef, useState} from 'react';
import {ActivityIndicator, FlatList, Image, Keyboard, KeyboardAvoidingView, Linking, Platform, Pressable, ScrollView, StyleSheet, Text, TextInput, View} from 'react-native';
import {useSafeAreaInsets} from 'react-native-safe-area-context';

import {Media, Message} from '../api';
import {Icon} from '../components/Icon';
import {ImageViewer} from '../components/ImageViewer';
import {phone} from '../phone';
import {Picked, pickPictures} from '../picker';
import {savePicture} from '../savePicture';
import {AppHeader, Avatar, Notice, Sheet, SheetRow} from '../components/ui';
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
  const [viewing, setViewing] = useState<Media | null>(null);
  const [chosen, setChosen] = useState<Message | null>(null);
  const list = useRef<FlatList<Message>>(null);
  const shown = useRef(0);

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
        onContentSizeChange={() => {
          // Down to a new text, but stay put when one was deleted.
          const n = messages?.length ?? 0;
          if (n >= shown.current) list.current?.scrollToEnd({animated: false});
          shown.current = n;
        }}
        onLayout={() => list.current?.scrollToEnd({animated: false})}
        renderItem={({item}) => (
          <Bubble
            m={item}
            onPicture={md => {
              Keyboard.dismiss();
              setViewing(md);
            }}
            onLongPress={() => setChosen(item)}
          />
        )}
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
      {viewing ? <PictureViewer key={viewing.id} md={viewing} onClose={() => setViewing(null)} /> : null}
      <Sheet visible={!!chosen} onClose={() => setChosen(null)} title="Message">
        {chosen?.body ? (
          <ScrollView style={styles.chosen}>
            <Text style={[styles.chosenText, {color: t.text}]} selectable>
              {chosen.body}
            </Text>
          </ScrollView>
        ) : null}
        <SheetRow
          icon="trash"
          label="Delete"
          detail="From sippy, on all your devices. They keep their copy."
          color={t.danger}
          onPress={() => {
            const m = chosen;
            setChosen(null);
            setError('');
            if (m) store.deleteMessage(m).catch(e => setError(`Couldn't delete it: ${e?.message ?? e}`));
          }}
        />
      </Sheet>
    </KeyboardAvoidingView>
  );
}

/** A received or sent picture, full screen, with Save and Close under it. */
function PictureViewer({md, onClose}: {md: Media; onClose: () => void}): React.JSX.Element {
  const insets = useSafeAreaInsets();
  const [save, setSave] = useState<'saving' | 'saved' | {error: string} | null>(null);
  const url = store.mediaUrl(md.id);
  const onSave = async () => {
    setSave('saving');
    try {
      await savePicture(url, md.id, md.type);
      setSave('saved');
    } catch (e: any) {
      setSave({error: e?.message ?? String(e)});
    }
  };
  const footer = (
    <View style={{paddingBottom: insets.bottom}}>
      <View style={styles.viewerActions}>
        <Pressable accessibilityRole="button" style={styles.viewerButton} onPress={onSave} disabled={save === 'saving' || save === 'saved'}>
          {save === 'saving' ? <ActivityIndicator size="small" color="#fff" /> : <Icon name={save === 'saved' ? 'check' : 'download'} size={18} color="#fff" />}
          <Text style={styles.viewerButtonText}>{save === 'saving' ? 'Saving…' : save === 'saved' ? 'Saved' : 'Save'}</Text>
        </Pressable>
        <Pressable accessibilityRole="button" style={styles.viewerButton} onPress={onClose}>
          <Icon name="close" size={18} color="#fff" />
          <Text style={styles.viewerButtonText}>Close</Text>
        </Pressable>
      </View>
      {save && typeof save === 'object' ? <Text style={styles.viewerError}>Couldn't save: {save.error}</Text> : null}
    </View>
  );
  return <ImageViewer uri={url} onClose={onClose} footer={footer} />;
}

/** One text. Hold it to copy from it or delete it. */
function Bubble({m, onPicture, onLongPress}: {m: Message; onPicture: (md: Media) => void; onLongPress: () => void}): React.JSX.Element {
  const t = useTheme();
  const mine = m.direction === 'out';
  const time = new Date(m.createdAt).toLocaleTimeString([], {hour: 'numeric', minute: '2-digit'});
  const status = m.status === 'sending' ? 'Sending…' : m.status === 'failed' ? `Not sent: ${m.error ?? ''}` : time;
  return (
    <View style={[styles.bubbleWrap, {alignItems: mine ? 'flex-end' : 'flex-start'}]}>
      {m.media?.map(md => <Attachment key={md.id} md={md} onPicture={onPicture} onLongPress={onLongPress} />)}
      {m.body ? (
        <Pressable onLongPress={onLongPress} style={[styles.bubble, {backgroundColor: mine ? t.bubbleUser : t.bubbleAssistant}]}>
          <Text style={{color: mine ? t.bubbleUserText : t.bubbleAssistantText, fontSize: 16}} selectable={Platform.OS === 'web'}>
            {m.body}
          </Text>
        </Pressable>
      ) : null}
      <Text style={[styles.meta, {color: m.status === 'failed' ? t.danger : t.textMuted}]}>{status}</Text>
    </View>
  );
}

function Attachment({md, onPicture, onLongPress}: {md: Media; onPicture: (md: Media) => void; onLongPress: () => void}): React.JSX.Element {
  const t = useTheme();
  const url = store.mediaUrl(md.id);
  if (md.type.startsWith('image/')) {
    return (
      <Pressable onPress={() => onPicture(md)} onLongPress={onLongPress} accessibilityLabel="Open picture">
        <Image source={{uri: url}} style={styles.photo} resizeMode="cover" />
      </Pressable>
    );
  }
  const kind = md.type.startsWith('video/') ? 'video' : md.type.startsWith('audio/') ? 'audio clip' : 'attachment';
  return (
    <Pressable onPress={() => Linking.openURL(url)} onLongPress={onLongPress} style={[styles.bubble, {backgroundColor: t.surfaceAlt}]}>
      <Text style={{color: t.primary}}>Open {kind} ({Math.ceil(md.size / 1024)} KB)</Text>
    </Pressable>
  );
}

const styles = StyleSheet.create({
  root: {flex: 1},
  photo: {width: 220, height: 220, borderRadius: 14, marginBottom: 4},
  chosen: {maxHeight: 220},
  chosenText: {fontSize: 16, padding: 16},
  viewerActions: {flexDirection: 'row', justifyContent: 'center', gap: 24, padding: 20},
  viewerButton: {flexDirection: 'row', alignItems: 'center', gap: 6, padding: 10},
  viewerButtonText: {color: '#fff', fontWeight: '700'},
  viewerError: {color: '#ff9b9b', textAlign: 'center', paddingHorizontal: 20, paddingBottom: 16},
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
