// SPDX-License-Identifier: MIT

import { afterEach, describe, expect, it, vi } from 'vitest';

import { DEBUG_KEY, readDebugToggle, scoped, setDebug } from './log';

// The logger's switch. The file name carries `.svelte.` only because the
// browser lane includes nothing else; nothing here touches a rune.

const memory = (): Storage => {
  const held = new Map<string, string>();

  return {
    get length() {
      return held.size;
    },
    clear: () => {
      held.clear();
    },
    getItem: (key) => held.get(key) ?? null,
    key: (index) => [...held.keys()][index] ?? null,
    removeItem: (key) => {
      held.delete(key);
    },
    setItem: (key, value) => {
      held.set(key, value);
    },
  };
};

afterEach(() => {
  setDebug(false);
  vi.restoreAllMocks();
});

describe('log', () => {
  it('debug query turns the verbose lines on and remembers it', () => {
    const storage = memory();

    expect(readDebugToggle('?debug=1', storage)).toBe(true);
    expect(storage.getItem(DEBUG_KEY)).toBe('1');
    // A later visit with no query keeps what the last one set.
    expect(readDebugToggle('', storage)).toBe(true);

    expect(readDebugToggle('?part=5&debug=0', storage)).toBe(false);
    expect(storage.getItem(DEBUG_KEY)).toBeNull();
    expect(readDebugToggle('', storage)).toBe(false);
  });

  it('debug toggle survives a storage that throws', () => {
    const broken = memory();
    broken.getItem = () => {
      throw new Error('blocked');
    };
    broken.setItem = () => {
      throw new Error('blocked');
    };

    expect(readDebugToggle('?debug=1', broken)).toBe(true);
    expect(readDebugToggle('', broken)).toBe(false);
  });

  it('info always writes, debug and trace only when verbose', () => {
    const info = vi.spyOn(console, 'info').mockImplementation(() => undefined);
    const debug = vi
      .spyOn(console, 'debug')
      .mockImplementation(() => undefined);
    const log = scoped('test');
    let built = 0;
    const lazy = () => {
      built += 1;

      return { n: built };
    };

    log.info('opened', { page: 1 });
    log.debug('rendered', lazy);
    log.trace('painted', lazy);
    expect(info).toHaveBeenCalledWith('[instructions:test]', 'opened', {
      page: 1,
    });
    expect(debug).not.toHaveBeenCalled();
    // A context given as a function is not built while the lines are off.
    expect(built).toBe(0);

    setDebug(true);
    log.debug('rendered', lazy);
    log.trace('painted', lazy);
    expect(debug).toHaveBeenCalledTimes(2);
    expect(built).toBe(2);
  });
});
