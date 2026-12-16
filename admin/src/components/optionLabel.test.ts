import { expect, test } from 'vitest';

import { optionLabel, readableOption } from './MultiSelectInput';

test('a value without a label reads as a label', () => {
    expect(readableOption('checked_in')).toBe('Checked in');
    expect(readableOption('beginners')).toBe('Beginners');
    expect(readableOption('a__b_')).toBe('A b');
    expect(readableOption('über')).toBe('Über');
    // A value with a capital letter is written as the developer wrote it.
    expect(readableOption('TypeScript')).toBe('TypeScript');
    expect(readableOption('iOS')).toBe('iOS');
});

test("the application's label wins", () => {
    expect(optionLabel({ optionLabels: { checked_in: 'In the house' } }, 'checked_in')).toBe('In the house');
    expect(optionLabel({}, 'checked_out')).toBe('Checked out');
});
