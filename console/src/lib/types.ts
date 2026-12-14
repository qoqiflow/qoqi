// What the daemon's API gives, as internal/flowd writes it.

export type Status = 'waiting' | 'running' | 'stopped' | 'done' | 'failed';

export const statuses: Status[] = ['waiting', 'running', 'stopped', 'done', 'failed'];

/** A value as the program writes it: JSON, with "$type" on structs and variants. */
export type Data = null | boolean | number | string | Data[] | { [key: string]: Data };

export interface Undo {
  step: string;
  argument: Data;
}

export interface View {
  id: string;
  flow: string;
  status: Status;
  birth: string;
  wakeAt?: string;
  fields?: Data;
  result?: Data;
  stopped?: string;
  steps?: Record<string, number>;
  phase?: string;
  undos?: Undo[];
  cancel?: string;
  parent?: string;
  children?: string[];
  awaits?: string[];
  stage?: string;
  pass?: number;
  version?: string; // the bytecode it runs, by its fingerprint
  replaying?: boolean; // resumed, and not yet at its next stage
  behind?: boolean; // alive on an older version than the one served
  ended?: string; // why a person ended it as it was
  aside?: string; // why it is set aside, neither run nor failed: its version's bytecode is of a format this qoqi does not read
}

export interface PlaceFrame {
  function: string;
  file?: string;
  line?: number;
  column?: number;
}

export interface Place {
  task: string;
  waiting?: string;
  until?: number;
  ready?: boolean;
  started: boolean;
  failed?: string;
  frames?: PlaceFrame[];
}

export interface Kept {
  key: string;
  result: Data;
  undos?: Undo[];
}

export interface Line {
  at: string;
  id?: string;
  text: string;
}

export interface Detail extends View {
  pinnedSchema?: Program;
  tasks: Place[];
  kept: Kept[];
  tries?: Record<string, number>;
  retries?: Record<string, string>;
  output: Line[];
  unanswered?: string[]; // the steps that left, their answer not kept: a person may answer them
  sending?: Sending[]; // the steps by a queue on their way
  stays?: string; // behind: why it stays on its version until its next stage
}

/** A step on its way to its queue: its last attempt, and what became of it. */
export interface Sending {
  key: string;
  step: string;
  queue: string;
  attempt: number;
  state: string;
  said?: string;
  again?: string;
}

export interface FlowCounts {
  name: string;
  instances: Partial<Record<Status, number>>;
}

export interface Type {
  kind:
    | 'int'
    | 'float'
    | 'bool'
    | 'string'
    | 'void'
    | 'any'
    | 'array'
    | 'option'
    | 'dict'
    | 'struct'
    | 'enum'
    | 'union'
    | 'function'
    | 'duration'
    | 'inbox'
    | 'other';
  name?: string;
  text: string;
  elem?: Type;
  of?: Type[];
}

export interface Field {
  name: string;
  type: Type;
  default?: boolean;
  doc?: string;
  optional?: boolean;
}

export interface Variant {
  name: string;
  values?: Field[];
  named?: boolean;
}

export interface Position {
  file: string;
  line: number;
}

export interface Decl {
  kind: 'struct' | 'enum';
  name: string;
  text: string;
  fields?: Field[];
  variants?: Variant[];
  doc?: string;
  at?: Position;
}

export interface FlowInfo {
  name: string;
  returns: Type;
  fields: Field[] | null;
  inboxes?: Field[]; // the fields messages come in by: no start gives them
  doc?: string;
  at?: Position;
  run?: Position;
}

export interface StepInfo {
  name: string;
  params: Field[] | null;
  returns: Type;
  once?: boolean;
  doc?: string;
  at?: Position;
}

export interface Program {
  entry: string;
  flows: FlowInfo[];
  steps: StepInfo[];
  types: Record<string, Decl>;
  files: string[];
}

export interface Source {
  file: string;
  lines: string[];
}

export interface Event {
  session?: string;
  kind: string;
  at: string;
  id?: string;
  instance?: View;
  step?: string;
  key?: string;
  once?: boolean;
  text?: string;
}

export interface DryRun {
  flow: string;
  fields: Data;
  taken?: View;
}

/** What a resume would do, found without doing it. */
export interface ResumePlan {
  took: string[] | null; // the steps it would find done, by their keys
  next: string[] | null; // what it would do then
  forget?: string[]; // the undos whose Err it would forget, to run them again
  stopped?: string; // what would stop it again
}

/** A version of a program deployed to the daemon. */
export interface DeployView {
  seq: number;
  program: string;
  version: string;
  at: string;
  flows: string[] | null;
  files?: string[];
  changes?: string[]; // what it changed of the stages of the version before
  moved: number; // instances that moved to it when it was deployed
  moving: number; // and that were to move to it at their next stage
  alive: number; // instances alive that run it now
  serving: boolean; // the version a new instance starts on
  removed?: boolean; // the program taken away, here
  sources?: Record<string, string>;
}

export interface DiffLine {
  kind: ' ' | '+' | '-';
  text: string;
}

export interface Hunk {
  oldStart: number;
  oldLines: number;
  newStart: number;
  newLines: number;
  lines: DiffLine[];
}

export interface FileDiff {
  file: string;
  status: 'added' | 'removed' | 'changed' | 'same';
  added: number;
  removed: number;
  hunks?: Hunk[];
}

/** What changed from one deploy to another. */
export interface Diff {
  from?: DeployView;
  to: DeployView;
  files: FileDiff[];
  stages?: string[];
}

/** Who asks: a person signed in, or a holder of the daemon's token. */
export interface Principal {
  user?: string;
  token?: boolean;
  renew?: boolean; // a password given them: changed before anything else
  operator?: boolean; // works with instances: does not deploy or change people
}

export interface AuthState {
  accounts: boolean; // whether the daemon keeps people at all
  me?: Principal;
  prefs?: Prefs;
}

/** A person's choices of the pages, kept by the daemon. */
export interface Prefs {
  runViews?: { name: string; query: string }[];
  runColumns?: string[];
  density?: 'comfortable' | 'compact';
  editorFontSize?: number;
  editorWrap?: boolean;
  weekStart?: 0 | 1;
}

export interface User {
  name: string;
  created: number;
  renew?: boolean; // to choose a password of their own at their next sign in
  operator?: boolean; // works with instances: does not deploy or change people
}

/** A program as the editor lists it. */
export interface WorkspaceProgram {
  program: string;
  files: string[];
  draft: boolean; // changed in the console, not deployed
  deployed?: string; // the version served
  updated?: number;
  author?: string;
}

export interface WorkspaceFile {
  file: string;
  text: string;
  updated?: number;
  author?: string;
}

/** A program opened in the editor: its draft, or what was deployed of it. */
export interface Opened {
  program: string;
  entry: string;
  draft: boolean;
  deployed?: string;
  files: WorkspaceFile[];
}

/** A diagnostic of the compiler. */
export interface Problem {
  severity: 'error' | 'warning' | 'info' | 'hint' | string;
  code?: string;
  message: string;
  file: string;
  line: number;
  column: number;
  endColumn?: number;
  suggestion?: string;
}

export interface Checked {
  ok: boolean;
  flows: string[];
  problems: Problem[];
  schema?: Program; // what the draft is, when it compiles
}

/** What a deploy did, or would do. */
export interface Report {
  seq?: number;
  program: string;
  version: string;
  before?: string;
  new?: boolean;
  same?: boolean;
  changes?: string[];
  said?: string[];
  moved: number; // moved to it while they waited
  passing?: string[]; // which moved
  moving: number; // move to it at their next stage, staying says why
  staying?: Move[];
}

/** What became of an instance on an older version, at a deploy. */
export interface Move {
  id: string;
  flow: string;
  from: string; // the version it runs
  moved: boolean;
  why?: string; // why it stays, until its next stage
}

export interface DraftDeploy extends Checked {
  report?: Report;
  why?: string[];
}

export interface DayStats {
  day: string;
  started: number;
  done: number;
  failed: number;
  stopped: number;
  steps: number;
}

export interface FlowStats {
  flow: string;
  program: string;
  started: number;
  done: number;
  failed: number;
  stopped: number;
  p50: number;
  p95: number;
  max: number;
}

export interface StepRuns {
  hour?: string;
  flow: string;
  step: string;
  runs: number;
}

export interface Stats {
  from: string;
  to: string;
  days: DayStats[];
  flows: FlowStats[];
  steps: StepRuns[];
  measures: { name: string; unit: string; samples: number; total: number }[];
  hours: number[][];
}

export interface MeasureDay {
  day: string;
  amount: number;
}

export interface MeasureSeries {
  attributes: Record<string, string>;
  total: number;
  count: number;
}

/** A measure the steps traced with trace.measure, over the days asked. */
export interface MeasureStats {
  name: string;
  unit: string;
  total: number;
  count: number;
  days: MeasureDay[];
  by: MeasureSeries[];
}

export interface Measures {
  from: string;
  to: string;
  /** Whose measures these are; every program's when absent. */
  program?: string;
  /** The programs that noted any over the days. */
  programs: string[];
  measures: MeasureStats[];
}

export interface TestCase {
  name: string;
  ok: boolean;
  message?: string;
  file?: string; // where it failed
  line?: number;
}

export interface TestFile {
  file: string;
  tests: TestCase[];
  passed: number;
  failed: number;
  problems?: Problem[]; // it does not compile
  failure?: string; // the run itself ended badly
  output?: string;
  ms: number;
}

export interface TestRun {
  ok: boolean;
  files: TestFile[];
  passed: number;
  failed: number;
}

/** A flow tried from a draft: in memory, its clock moved by hand. */
export interface Trial {
  id: string;
  program: string;
  flow: string;
  clock: string;
  elapsed: number;
  instance: Detail;
  calls: Record<string, number>;
  replaced: Record<string, Data>;
  said: string[];
}

export interface Run extends View {
  program: string;
  started: number;
  updated: number;
  stepCount: number;
  retries: number;
  duration: number;
}

export interface JournalEntry {
  session?: string;
  seq: number;
  at: number;
  id: string;
  birth: string;
  kind: string;
  label: string;
  key?: string;
}

export interface Page<T> {
  items: T[];
  total: number;
  next?: string;
  previous?: string;
}

export interface AgentTurn {
  key: string;
  id: string;
  birth: string;
  at: number;
  sessionId: string;
  index: number;
  status: string;
  tokens: number;
  outputTokens: number;
  calls: number;
  elapsedMs: number;
  costMicros: number | null;
  prompt?: string;
  answer?: string;
  limits: { turns: number; calls: number; totalTokens: number; outputTokens: number; elapsedMs: number; costMicros: number };
  turn: {
    model: string;
    modelMs: number;
    usage: { input: number; output: number; cacheRead: number; cacheWrite: number };
    calls?: { name: string; durationMs: number; failed: boolean; input?: string; output?: string }[];
  };
}
