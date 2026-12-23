import { describe, expect, it } from 'vitest';
import {
	formatProjectNameInput,
	normalizeProjectName,
	workspaceCardTitleClass
} from './projectName';

describe('projectName Title Case utilities', () => {
	it.each([
		['', ''],
		['InVentory sYsTEM', 'Inventory System'],
		['inventory system', 'Inventory System'],
		['INVENTORY SYSTEM', 'Inventory System'],
		['direct-selling', 'Direct-Selling'],
		['unilevel membership & direct-selling portal', 'Unilevel Membership & Direct-Selling Portal'],
		["client's portal", "Client's Portal"],
		['CLIENT’S PORTAL', 'Client’s Portal'],
		['system (beta)', 'System (Beta)'],
		['Inventory v2', 'Inventory V2'],
		['2nd quarter roadmap', '2nd Quarter Roadmap'],
		['  inVentory   sYsTEM  ', '  Inventory   System  '],
		['café & résumé tracker', 'Café & Résumé Tracker']
	])('formatProjectNameInput(%j) -> %j', (input, expected) => {
		expect(formatProjectNameInput(input)).toBe(expected);
	});

	it('preserves trailing space mid-typing while formatting previous words', () => {
		expect(formatProjectNameInput('inVentory ')).toBe('Inventory ');
	});

	it('normalizeProjectName trims surrounding whitespace and applies Title Case', () => {
		expect(normalizeProjectName('  InVentory sYsTEM  ')).toBe('Inventory System');
		expect(normalizeProjectName('  direct-selling portal ')).toBe('Direct-Selling Portal');
		expect(normalizeProjectName('   ')).toBe('');
	});

	it('workspaceCardTitleClass selects responsive bold tiers across exact character boundaries', () => {
		const short28 = 'A'.repeat(28);
		const med29 = 'A'.repeat(29);
		const med55 = 'A'.repeat(55);
		const long56 = 'A'.repeat(56);

		expect(workspaceCardTitleClass(short28)).toBe(
			'min-w-0 break-words text-base font-bold leading-snug'
		);
		expect(workspaceCardTitleClass(`  ${short28}  `)).toBe(
			'min-w-0 break-words text-base font-bold leading-snug'
		);
		expect(workspaceCardTitleClass(med29)).toBe(
			'min-w-0 break-words text-sm font-bold leading-snug'
		);
		expect(workspaceCardTitleClass(med55)).toBe(
			'min-w-0 break-words text-sm font-bold leading-snug'
		);
		expect(workspaceCardTitleClass(long56)).toBe(
			'min-w-0 break-words text-[13px] font-bold leading-snug line-clamp-3'
		);
	});
});
