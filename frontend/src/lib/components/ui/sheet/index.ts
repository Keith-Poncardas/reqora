import { Dialog as DialogPrimitive } from 'bits-ui';
import Content, { sheetVariants, type SheetSide } from './sheet-content.svelte';
import Overlay from './sheet-overlay.svelte';
import Header from './sheet-header.svelte';
import Title from './sheet-title.svelte';
import Description from './sheet-description.svelte';

const Root = DialogPrimitive.Root;
const Trigger = DialogPrimitive.Trigger;
const Close = DialogPrimitive.Close;

export {
	Root,
	Trigger,
	Close,
	Overlay,
	Content,
	Header,
	Title,
	Description,
	sheetVariants,
	type SheetSide,
	Root as Sheet,
	Trigger as SheetTrigger,
	Close as SheetClose,
	Overlay as SheetOverlay,
	Content as SheetContent,
	Header as SheetHeader,
	Title as SheetTitle,
	Description as SheetDescription
};
