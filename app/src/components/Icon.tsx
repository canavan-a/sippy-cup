import React from 'react';
import {
  Check,
  ChevronDown,
  ChevronLeft,
  Delete,
  Grid3x3,
  Image as ImageIcon,
  LucideIcon,
  MessageSquare,
  Mic,
  Pencil,
  MicOff,
  Phone,
  PhoneIncoming,
  PhoneMissed,
  PhoneOff,
  PhoneOutgoing,
  Plus,
  Send,
  Settings,
  Volume2,
  X,
} from 'lucide-react-native';

// lucide, as in super-chat and super-badger, so the apps draw icons alike.
// On web it renders through react-native-svg's DOM shapes (vite.config.ts).
export type IconName =
  | 'gear'
  | 'back'
  | 'chevron-down'
  | 'plus'
  | 'phone'
  | 'phone-in'
  | 'phone-out'
  | 'phone-missed'
  | 'phone-off'
  | 'message'
  | 'keypad'
  | 'send'
  | 'image'
  | 'mic'
  | 'mic-off'
  | 'speaker'
  | 'close'
  | 'check'
  | 'backspace'
  | 'edit';

const ICONS: Record<IconName, LucideIcon> = {
  edit: Pencil,
  gear: Settings,
  back: ChevronLeft,
  'chevron-down': ChevronDown,
  plus: Plus,
  phone: Phone,
  'phone-in': PhoneIncoming,
  'phone-out': PhoneOutgoing,
  'phone-missed': PhoneMissed,
  'phone-off': PhoneOff,
  message: MessageSquare,
  keypad: Grid3x3,
  send: Send,
  image: ImageIcon,
  mic: Mic,
  'mic-off': MicOff,
  speaker: Volume2,
  close: X,
  check: Check,
  backspace: Delete,
};

export function Icon({name, size = 20, color = '#000', strokeWidth = 2}: {name: IconName; size?: number; color?: string; strokeWidth?: number}): React.JSX.Element {
  const C = ICONS[name];
  return <C size={size} color={color} strokeWidth={strokeWidth} fill="none" />;
}
