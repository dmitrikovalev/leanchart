// Wire messages of /ws, mirrored from server/internal/hub and
// server/internal/symbol. Fixtures: testdata/protocol.
//
// Every server frame is a JSON array of messages (the hub sends everything
// queued for a client at once).

/** [open time (Unix s), open, high, low, close, volume or null]. */
export type BarTuple = [number, number, number, number, number, number | null];

export interface ColumnsJSON {
  t: number[];
  o: number[];
  h: number[];
  l: number[];
  c: number[];
  v: (number | null)[];
}

export type ServerMessage =
  | { t: "hello"; version: string; srv: number }
  /** Answer to attach: the last closed bars and the forming bar of (s, tf). */
  | {
      t: "snap";
      id: number;
      s: string;
      tf: string;
      bars: ColumnsJSON;
      f: BarTuple | null;
      first: number;
      srv: number;
    }
  /** The whole bar after a tick; ts is the tick's time (ms), srv the server receive time (ms). */
  | {
      t: "bar";
      s: string;
      tf: string;
      b: BarTuple;
      ts: number;
      srv: number;
      /** 1: the bar comes from history after an upstream outage (a backfill). */
      bf?: 1;
    }
  | { t: "pong"; c: number; srv: number }
  | { t: "error"; id: number; error: string };

export type ClientMessage =
  | { op: "attach"; id: number; s: string; tf: string; n?: number }
  | { op: "detach"; s: string; tf: string }
  | { op: "ping"; c: number };

/** A symbol from GET /api/symbols. */
export interface SymbolInfo {
  symbol: string;
  name: string;
  kind: "live" | "replay" | "synthetic";
  has_volume: boolean;
  precision: number;
  /** True when the data is Twelve Data's and the attribution must show (plan D20). */
  attribution: boolean;
}
