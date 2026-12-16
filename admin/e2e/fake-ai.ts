import http from 'node:http';
import type { AddressInfo } from 'node:net';

// A stand-in for Anthropic's Messages API on loopback, for the AI tests
// (ai.e2e.ts, ADR 0053): the browser tests never reach a real provider and
// use no real key. It answers Translate with each value marked "FR · " (a
// test's stand-in for French, so a screenshot shows what came from it) and
// Alt text with one fixed sentence, and lists one model.

interface Block {
    type: string;
    text?: string;
}

// userText returns the text blocks of a request's user message, and
// whether it carries an image.
function userText(body: { messages?: { content?: Block[] }[] }): { text: string; image: boolean } {
    let text = '';
    let image = false;
    for (const m of body.messages ?? []) {
        for (const b of m.content ?? []) {
            if (b.type === 'text') {
                text += b.text ?? '';
            }
            if (b.type === 'image') {
                image = true;
            }
        }
    }
    return { text, image };
}

function translate(text: string): string {
    const start = text.indexOf('<content>');
    const end = text.indexOf('</content>');
    const fields = JSON.parse(text.slice(start + '<content>'.length, end)) as Record<string, string>;
    const out: Record<string, string> = {};
    for (const [key, value] of Object.entries(fields)) {
        // Markdown keeps its shape: every paragraph is marked, images too
        // stay where they are.
        out[key] = value
            .split('\n\n')
            .map((p) => (p.startsWith('![') || p.startsWith('#') || p.startsWith('-') ? p : `FR · ${p}`))
            .join('\n\n');
    }
    return JSON.stringify(out);
}

export const fakeAltText = 'A small sample image used by the browser tests.';

// startFakeAI serves the stand-in on a free port and returns its address.
export async function startFakeAI(): Promise<{ url: string; close: () => void }> {
    const server = http.createServer((req, res) => {
        let raw = '';
        req.on('data', (d) => (raw += d));
        req.on('end', () => {
            const send = (status: number, body: unknown) => {
                res.writeHead(status, { 'Content-Type': 'application/json' });
                res.end(JSON.stringify(body));
            };
            const path = (req.url ?? '').split('?')[0];
            if (req.method === 'GET' && path === '/v1/models') {
                send(200, {
                    data: [
                        {
                            type: 'model',
                            id: 'claude-opus-5-5',
                            display_name: 'Claude Opus 5.5',
                            created_at: '2026-10-01T00:00:00Z',
                            lifecycle: 'active',
                            capabilities: {
                                image_input: { supported: true },
                                structured_outputs: { supported: true },
                                effort: { supported: true, low: { supported: true } },
                            },
                        },
                    ],
                    has_more: false,
                    first_id: 'claude-opus-5-5',
                    last_id: 'claude-opus-5-5',
                });
                return;
            }
            if (req.method !== 'POST' || path !== '/v1/messages') {
                send(404, { type: 'error', error: { type: 'not_found_error', message: 'not found' } });
                return;
            }
            const body = JSON.parse(raw || '{}');
            const { text, image } = userText(body);
            const answer = image ? fakeAltText : translate(text);
            send(200, {
                id: 'msg_fake',
                type: 'message',
                role: 'assistant',
                model: body.model,
                content: [{ type: 'text', text: answer }],
                stop_reason: 'end_turn',
                stop_sequence: null,
                usage: { input_tokens: 240, output_tokens: 60 },
            });
        });
    });
    await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
    const { port } = server.address() as AddressInfo;
    return { url: `http://127.0.0.1:${port}`, close: () => server.close() };
}
