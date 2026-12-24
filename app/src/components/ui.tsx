// The shared pieces, in super-chat's style: one header bar (back, avatar,
// title and subtitle, icon actions), avatar discs and a small pop-up sheet.
import React from 'react';
import {ActivityIndicator, Modal, Pressable, StyleSheet, Text, TextInput, TextInputProps, View, ViewStyle} from 'react-native';

import {SipState} from '../api';
import {Theme, useTheme} from '../theme';
import {Icon, IconName} from './Icon';

export function Button({
  title,
  onPress,
  kind = 'primary',
  busy,
  disabled,
  style,
}: {
  title: string;
  onPress: () => void;
  kind?: 'primary' | 'plain' | 'danger' | 'success';
  busy?: boolean;
  disabled?: boolean;
  style?: ViewStyle;
}): React.JSX.Element {
  const t = useTheme();
  const bg = {primary: t.primary, plain: t.surfaceAlt, danger: t.danger, success: t.success}[kind];
  const fg = kind === 'plain' ? t.text : t.primaryText;
  return (
    <Pressable
      accessibilityRole="button"
      onPress={onPress}
      disabled={disabled || busy}
      style={({pressed}) => [styles.button, {backgroundColor: bg, opacity: disabled ? 0.5 : pressed ? 0.8 : 1}, style]}>
      {busy ? <ActivityIndicator color={fg} /> : <Text style={[styles.buttonText, {color: fg}]}>{title}</Text>}
    </Pressable>
  );
}

export function Field(props: TextInputProps & {label?: string}): React.JSX.Element {
  const t = useTheme();
  const {label, style, ...rest} = props;
  return (
    <View style={styles.field}>
      {label ? <Text style={[styles.label, {color: t.textMuted}]}>{label}</Text> : null}
      <TextInput
        placeholderTextColor={t.textMuted}
        {...rest}
        style={[styles.input, {color: t.text, backgroundColor: t.surface, borderColor: t.border}, style]}
      />
    </View>
  );
}

export interface HeaderAction {
  icon: IconName;
  label: string;
  onPress: () => void;
}

/**
 * The bar across the top: back, an optional avatar, title and subtitle on
 * the left; actions on the right. center: something centered in the bar
 * (home's number picker), with the two sides sharing the rest equally.
 */
export function AppHeader({
  title,
  subtitle,
  onBack,
  avatar,
  actions,
  right,
  center,
  balanced = true,
  onTitlePress,
}: {
  title: React.ReactNode;
  subtitle?: string;
  onBack?: () => void;
  avatar?: React.ReactNode;
  actions?: HeaderAction[];
  // Anything else on the right, before the actions (e.g. a switch).
  right?: React.ReactNode;
  center?: React.ReactNode;
  // With a center: true keeps the sides equal (exactly centered); false lets
  // the center take whatever the sides leave (narrow screens).
  balanced?: boolean;
  // Makes the avatar and title one button (a conversation's person).
  onTitlePress?: () => void;
}): React.JSX.Element {
  const t = useTheme();
  return (
    <View style={styles.header}>
      <View style={[styles.headerSide, (!center || !balanced) && styles.headerShrink, !center && styles.headerGrow]}>
      {onBack ? (
        <Pressable style={styles.headerBack} onPress={onBack} accessibilityRole="button" accessibilityLabel="Back" hitSlop={8}>
          <Icon name="back" size={22} color={t.text} />
        </Pressable>
      ) : null}
      <Pressable
        disabled={!onTitlePress}
        onPress={onTitlePress}
        accessibilityRole={onTitlePress ? 'button' : undefined}
        style={({pressed}) => [styles.headerWho, pressed && {opacity: 0.7}]}>
      {avatar ? <View style={styles.headerAvatar}>{avatar}</View> : null}
      <View style={styles.headerText}>
        {typeof title === 'string' ? (
          <Text style={[styles.headerTitle, {color: t.text}]} numberOfLines={1}>
            {title}
          </Text>
        ) : (
          title
        )}
        {subtitle ? (
          <Text style={[styles.headerSubtitle, {color: t.textMuted}]} numberOfLines={1}>
            {subtitle}
          </Text>
        ) : null}
      </View>
      </Pressable>
      </View>
      {center ? <View style={[styles.headerCenter, !balanced && styles.headerCenterFill]}>{center}</View> : null}
      <View style={[styles.headerSide, styles.headerRight, (!center || !balanced) && styles.headerShrink]}>
        {right}
        {actions?.map(a => (
          <IconButton key={a.label} icon={a.icon} label={a.label} onPress={a.onPress} />
        ))}
      </View>
    </View>
  );
}

export function IconButton({icon, label, onPress, color, size = 20}: {icon: IconName; label: string; onPress: () => void; color?: string; size?: number}): React.JSX.Element {
  const t = useTheme();
  return (
    <Pressable style={styles.iconButton} onPress={onPress} accessibilityLabel={label} accessibilityRole="button" hitSlop={6}>
      <Icon name={icon} size={size} color={color ?? t.text} />
    </Pressable>
  );
}

/** A person's disc: a quiet circle with a phone icon (we only know numbers). */
export function Avatar({size = 44}: {peer: string; size?: number}): React.JSX.Element {
  const t = useTheme();
  return (
    <View style={[styles.avatar, {width: size, height: size, borderRadius: size / 2, backgroundColor: t.surfaceAlt}]}>
      <Icon name="phone" size={size * 0.4} color={t.textMuted} />
    </View>
  );
}

/** A small menu over a dimmed backdrop; tap outside to close. */
export function Sheet({
  visible,
  onClose,
  title,
  children,
}: {
  visible: boolean;
  onClose: () => void;
  title?: string;
  children: React.ReactNode;
}): React.JSX.Element {
  const t = useTheme();
  return (
    <Modal visible={visible} transparent animationType="fade" onRequestClose={onClose}>
      <Pressable style={[styles.backdrop, styles.backdropCenter]} onPress={onClose}>
        <Pressable style={[styles.sheet, {backgroundColor: t.surface, borderColor: t.border}]} onPress={() => {}}>
          {title ? <Text style={[styles.sheetTitle, {color: t.textMuted, borderBottomColor: t.border}]}>{title}</Text> : null}
          {children}
        </Pressable>
      </Pressable>
    </Modal>
  );
}

export function SheetRow({icon, label, detail, onPress, right, color}: {icon?: IconName; label: string; detail?: string; onPress: () => void; right?: React.ReactNode; color?: string}): React.JSX.Element {
  const t = useTheme();
  return (
    <Pressable style={({pressed}) => [styles.sheetRow, pressed && {backgroundColor: t.surfaceAlt}]} onPress={onPress}>
      {icon ? <Icon name={icon} size={18} color={color ?? t.text} /> : null}
      <View style={{flex: 1}}>
        <Text style={[styles.sheetText, {color: color ?? t.text}]}>{label}</Text>
        {detail ? <Text style={{color: t.textMuted, fontSize: 12}}>{detail}</Text> : null}
      </View>
      {right}
    </Pressable>
  );
}

/** A line's registration as a dot color. */
export function statusColor(t: Theme, s: SipState['status'] | undefined, connected = true): string {
  if (!connected) return t.danger;
  return s === 'registered' ? t.success : s === 'registering' ? t.warning : t.danger;
}

export const STATUS_LABEL: Record<SipState['status'], string> = {
  off: 'Off',
  registering: 'Connecting…',
  registered: 'Online',
  failed: 'Offline',
};

export function Empty({title, text}: {title?: string; text: string}): React.JSX.Element {
  const t = useTheme();
  return (
    <View style={styles.empty}>
      {title ? <Text style={[styles.emptyTitle, {color: t.text}]}>{title}</Text> : null}
      <Text style={[styles.emptyText, {color: t.textMuted}]}>{text}</Text>
    </View>
  );
}

/** A thin notice strip under the header. */
export function Notice({text, kind = 'warning', action}: {text: string; kind?: 'warning' | 'danger' | 'muted'; action?: React.ReactNode}): React.JSX.Element {
  const t = useTheme();
  const c = {warning: [t.warning, t.warningBg], danger: [t.danger, t.dangerBg], muted: [t.textMuted, t.surface]}[kind];
  return (
    <View style={[styles.notice, {backgroundColor: c[1], borderBottomColor: t.border}]}>
      <Text style={[styles.noticeText, {color: c[0]}]}>{text}</Text>
      {action}
    </View>
  );
}

const styles = StyleSheet.create({
  button: {paddingVertical: 12, paddingHorizontal: 18, borderRadius: 10, alignItems: 'center', justifyContent: 'center'},
  buttonText: {fontSize: 16, fontWeight: '600'},
  field: {marginBottom: 14},
  label: {fontSize: 13, marginBottom: 6},
  input: {borderWidth: 1, borderRadius: 10, paddingHorizontal: 12, paddingVertical: 10, fontSize: 16},
  header: {flexDirection: 'row', alignItems: 'center', gap: 8, paddingHorizontal: 12, paddingVertical: 10, minHeight: 58},
  // With a center: both sides flex equally so the center is truly centered.
  headerSide: {flex: 1, flexBasis: 0, minWidth: 0, flexDirection: 'row', alignItems: 'center'},
  headerGrow: {flex: 1, flexBasis: 'auto'},
  headerShrink: {flex: 0, flexBasis: 'auto'},
  headerRight: {justifyContent: 'flex-end', gap: 6},
  headerCenter: {flexShrink: 1, minWidth: 0, alignItems: 'center'},
  headerCenterFill: {flex: 1},
  headerBack: {width: 36, height: 36, alignItems: 'center', justifyContent: 'center', marginRight: 4, marginLeft: -6},
  headerAvatar: {marginRight: 10},
  headerWho: {flex: 1, minWidth: 0, flexDirection: 'row', alignItems: 'center'},
  headerText: {flex: 1, minWidth: 0},
  headerTitle: {fontSize: 16, fontWeight: '700'},
  headerSubtitle: {fontSize: 11, marginTop: 1},
  iconButton: {width: 36, height: 36, alignItems: 'center', justifyContent: 'center'},
  avatar: {alignItems: 'center', justifyContent: 'center'},
  backdrop: {flex: 1, backgroundColor: 'rgba(0,0,0,0.35)'},
  backdropCenter: {justifyContent: 'center', alignItems: 'center', padding: 32},
  sheet: {minWidth: 230, maxWidth: 360, borderRadius: 12, paddingVertical: 6, borderWidth: 1},
  sheetTitle: {paddingHorizontal: 16, paddingTop: 10, paddingBottom: 8, fontSize: 13, fontWeight: '700', borderBottomWidth: 1},
  sheetRow: {flexDirection: 'row', alignItems: 'center', gap: 12, paddingHorizontal: 16, paddingVertical: 13},
  sheetText: {fontSize: 15, fontWeight: '600'},
  empty: {flex: 1, alignItems: 'center', justifyContent: 'center', gap: 10, padding: 32, marginTop: 40},
  emptyTitle: {fontSize: 18, fontWeight: '800'},
  emptyText: {textAlign: 'center', maxWidth: 320},
  notice: {flexDirection: 'row', alignItems: 'center', gap: 10, paddingVertical: 8, paddingHorizontal: 16, borderBottomWidth: 1},
  noticeText: {flex: 1, fontSize: 12, fontWeight: '600'},
});

/**
 * Nothing while a line is up; a small dot when it isn't (amber while it
 * connects, red when it's down or the server can't be reached).
 */
export function OfflineDot({status, connected = true, size = 7}: {status: SipState['status'] | undefined; connected?: boolean; size?: number}): React.JSX.Element | null {
  const t = useTheme();
  if (connected && status === 'registered') return null;
  return (
    <View
      accessibilityLabel={!connected ? 'Server offline' : status === 'registering' ? 'Connecting' : 'Offline'}
      style={{width: size, height: size, borderRadius: size / 2, backgroundColor: statusColor(t, status, connected)}}
    />
  );
}
