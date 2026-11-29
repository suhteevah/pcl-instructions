// SPDX-License-Identifier: MIT

// The module's logger. The host offers modules none, so this is the one place
// in the bundle that writes to the console (frontend-logging.md: a logger,
// never `console` in a component). Structured calls only: a message and a
// context object, never a payload and never a name or a path of a file.
//
// `error`, `warn` and `info` always write. `debug` and `trace` write when the
// verbose lines are on, and a context given as a function is not built while
// they are off.
//
// The verbose lines are the UI's dev toggle. They are on when this browser
// holds `pcl-instructions:debug` = `1` in localStorage, read once when the
// bundle loads. Visiting any page of the module with `?debug=1` sets it and
// `?debug=0` clears it, so a person turns it on from a phone with no console.

type Context = Record<string, unknown> | (() => Record<string, unknown>);

/** The localStorage key of the UI's verbose toggle. */
export const DEBUG_KEY = 'pcl-instructions:debug';

let debugging = false;

/** Turns the verbose lines on or off. */
export const setDebug = (on: boolean): void => {
  debugging = on;
};

/**
 * Reads the toggle from a query and a storage, writes back what the query
 * asked for, and answers whether the verbose lines are on. A storage that
 * throws (a private window, blocked site data) leaves only the query to go by.
 */
export const readDebugToggle = (
  search: string,
  storage: Storage | undefined,
): boolean => {
  const asked = new URLSearchParams(search).get('debug');
  try {
    if (asked === '1') storage?.setItem(DEBUG_KEY, '1');
    if (asked === '0') storage?.removeItem(DEBUG_KEY);
  } catch {
    // Not remembered; this visit still follows the query.
  }
  if (asked === '1') return true;
  if (asked === '0') return false;
  try {
    return storage?.getItem(DEBUG_KEY) === '1';
  } catch {
    return false;
  }
};

const browserStorage = (): Storage | undefined => {
  try {
    return typeof localStorage === 'undefined' ? undefined : localStorage;
  } catch {
    return undefined;
  }
};

// Read at load. The bundle is also evaluated where there is no page.
if (typeof location !== 'undefined') {
  setDebug(readDebugToggle(location.search, browserStorage()));
}

const PREFIX = 'instructions';

const context = (given: Context | undefined): Record<string, unknown> =>
  typeof given === 'function' ? given() : (given ?? {});

/** A logger whose lines carry the scope. */
export const scoped = (scope: string) => {
  const tag = `[${PREFIX}:${scope}]`;

  return {
    error: (message: string, given?: Context): void => {
      // eslint-disable-next-line no-console -- the one place that writes
      console.error(tag, message, context(given));
    },
    warn: (message: string, given?: Context): void => {
      // eslint-disable-next-line no-console -- the one place that writes
      console.warn(tag, message, context(given));
    },
    info: (message: string, given?: Context): void => {
      // eslint-disable-next-line no-console -- the one place that writes
      console.info(tag, message, context(given));
    },
    debug: (message: string, given?: Context): void => {
      if (!debugging) return;
      // eslint-disable-next-line no-console -- the one place that writes
      console.debug(tag, message, context(given));
    },
    /** The finest lines, per frame or per gesture step. */
    trace: (message: string, given?: Context): void => {
      if (!debugging) return;
      // eslint-disable-next-line no-console -- the one place that writes
      console.debug(tag, `trace: ${message}`, context(given));
    },
  };
};
