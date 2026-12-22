import 'server-only';

// One JSON object per line on stdout/stderr, the shape the hosting platform's log search
// reads. Callers pass identifiers and codes, never secrets or connection strings.

type Level = 'debug' | 'info' | 'warn' | 'error';
type Fields = Record<string, unknown>;

function errorFields(err: unknown): Fields {
  if (err instanceof Error) {
    const out: Fields = { err: err.message, errName: err.name };
    if (err.cause instanceof Error) out.cause = err.cause.message;
    return out;
  }
  return { err: String(err) };
}

function write(level: Level, msg: string, fields: Fields) {
  const line = JSON.stringify({ time: new Date().toISOString(), level, msg, ...fields });
  if (level === 'error' || level === 'warn') console.error(line);
  else console.log(line);
}

export const log = {
  debug: (msg: string, f: Fields = {}) => {
    if (process.env.TESSERA_LOG_LEVEL === 'debug') write('debug', msg, f);
  },
  info: (msg: string, f: Fields = {}) => write('info', msg, f),
  warn: (msg: string, f: Fields = {}) => write('warn', msg, f),
  error: (msg: string, err: unknown, f: Fields = {}) => write('error', msg, { ...f, ...errorFields(err) }),
};
