// SPDX-License-Identifier: MIT

// A stub host: everything the module receives, built over a fetch that answers
// from a table. The client is a real `PrusaConnect` in session mode, so the
// request the page causes is the request a browser would send.
import { PrusaConnect } from '@prusa/connect';
import type { ReadonlyFleet } from '@prusa/connect-ui/domain';
import { registerCatalogue, translateFor } from '@prusa/connect-ui/i18n';
import type { CardProps, ModuleHost } from '@prusa/connect-ui/slots';
import {
  buildRegister,
  modulePageHref,
  noComponents,
} from '@prusa/connect-ui/slots';
import type { Component } from 'svelte';

import english from '../locales/en.json';

/** The namespace the module is installed under in every test. */
export const NAMESPACE = 'com.github.aux.suhteevah.pcl-instructions';

/** The module's mount, which every one of its routes is under. */
export const MOUNT = `/api/v1/modules/${NAMESPACE}`;

/** One request the module made, as the stub recorded it. */
export interface Call {
  readonly method: string;
  readonly path: string;
  readonly search: string;
  readonly query: URLSearchParams;
  /** The JSON body the request carried, parsed, or undefined. */
  readonly body: unknown;
}

/** One answer. A refusal carries the module's own problem document. */
export interface Answer {
  readonly status: number;
  readonly body?: unknown;
}

/**
 * A route answers with a fixed reply, or from a function of the request. A
 * `Response` is handed over as it is: a file's bytes, or an answer whose
 * `redirected` flag a test set.
 */
export type Reply = Answer | Response;
export type Route = Reply | ((call: Call) => Reply | Promise<Reply>);

export interface Stub {
  host: ModuleHost;
  calls: Call[];
  pages: Record<string, Component>;
  /** The dashboard cards the module registered, by their manifest id. */
  cards: Record<string, Component<CardProps>>;
  /** The calls made to one `METHOD path`. */
  made(key: string): Call[];
}

/** A refusal in the module's own shape. */
export const refusal = (
  status: number,
  code: string,
  detail = code,
): Answer => ({
  status,
  body: {
    type: 'about:blank',
    status,
    code,
    title: code,
    detail,
    params: {},
    retryable: false,
  },
});

const noFleet: ReadonlyFleet = {
  devices: [],
  loading: false,
  loaded: true,
  error: undefined,
  device: () => undefined,
};

const addressOf = (input: RequestInfo | URL): string => {
  if (typeof input === 'string') return input;

  return input instanceof URL ? input.href : input.url;
};

/** Builds a host whose fetch answers each call from the table. */
export const stubHost = (
  routes: Readonly<Record<string, Route>> = {},
): Stub => {
  registerCatalogue(NAMESPACE, 'en', english);

  const calls: Call[] = [];

  const fetcher: typeof globalThis.fetch = (input, init) => {
    const url = new URL(addressOf(input), 'http://module.test');
    const method = init?.method ?? 'GET';
    const call: Call = {
      method,
      path: url.pathname,
      search: url.search,
      query: url.searchParams,
      body:
        typeof init?.body === 'string'
          ? (JSON.parse(init.body) as unknown)
          : undefined,
    };
    calls.push(call);

    const route = routes[`${method} ${url.pathname}`];
    let reply: Reply | Promise<Reply>;
    if (route === undefined) {
      reply = refusal(404, 'test/NO_ROUTE', `${method} ${url.pathname}`);
    } else {
      reply = typeof route === 'function' ? route(call) : route;
    }

    return Promise.resolve(reply).then((made) =>
      made instanceof Response
        ? made
        : new Response(
            made.body === undefined ? null : JSON.stringify(made.body),
            {
              status: made.status,
              headers: {
                'content-type':
                  made.status >= 400
                    ? 'application/problem+json'
                    : 'application/json',
              },
            },
          ),
    );
  };

  const pages: Record<string, Component> = {};
  const cards: Record<string, Component<CardProps>> = {};

  const host: ModuleHost = {
    client: new PrusaConnect({
      auth: { kind: 'session' },
      fetch: fetcher,
      retryDelay: 0,
    }),
    principal: { id: 'user:demo', grants: [] },
    fleet: noFleet,
    store: {
      get: () => undefined,
      set: () => undefined,
      delete: () => undefined,
      keys: () => [],
    },
    t: translateFor(NAMESPACE),
    signal: new AbortController().signal,
    namespace: NAMESPACE,
    self: 'sink:test',
    pageHref: (path) => modulePageHref(NAMESPACE, path),
    components: noComponents,
    register: buildRegister({
      page: (path, component) => {
        pages[path] = component;
      },
      section: () => undefined,
      action: () => undefined,
      card: (id, component) => {
        cards[id] = component;
      },
    }),
  };

  return {
    host,
    calls,
    pages,
    cards,
    made: (key) =>
      calls.filter((call) => `${call.method} ${call.path}` === key),
  };
};
