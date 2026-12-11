// One place for every visible string, and one object per language. Adding a
// language is adding an object with its own `_name`; the menu, the stored
// choice and the fallback all follow from the table without another edit.
//
// Technical nouns — model, backend, context, quant, key, route, remote — stay
// English in every language, because that is what they are called in hub.json
// and in the API.
const STRINGS = {
  en: {
    _name: 'English',
    nav_overview: 'Overview',
    nav_models: 'Models',
    nav_backends: 'Backends',
    nav_routes: 'Routes',
    nav_try: 'Try',
    key_placeholder: 'key',
    key_aria: 'bearer key',
    forget: 'forget',
    lang_aria: 'language',
    theme_to_dark: 'Dark',
    theme_to_light: 'Light',
    banner_key: 'A key is required. Paste one above; it is kept for this tab only and used for every call.',
    banner_unreachable: 'The hub could not be reached: ',
    banner_state: 'The hub answered %s for its state.',

    ov_lede: 'One OpenAI-shaped endpoint in front of every model this machine can reach.',
    ov_version: 'version',
    ov_host: 'host',
    ov_uptime: 'uptime',
    ov_models: 'models',
    ov_backends: 'backends',
    ov_loaded: 'loaded',
    ov_memory: 'Memory',
    ov_no_budget: 'No backend declares a budget, so every model may be resident at once.',
    ov_conflicts: 'Conflicts',
    ov_conflict_tail: 'is served by %s and %s; only %s answers.',
    ov_wait_key: 'Waiting for a key.',

    models_lede: 'Every model this hub can serve. Click a row for its facts.',
    col_model: 'Model',
    col_backend: 'Backend',
    col_context: 'Context',
    col_quant: 'Quant',
    col_size: 'Size',
    col_state: 'State',
    state_loaded: 'loaded',
    state_idle: 'idle',
    models_filter: 'filter by id or backend',
    models_none: 'No model is listed. Check hub.json and the modelmux log.',
    models_no_match: 'No model matches.',
    models_remote: 'remote',
    detail_backend: 'backend',
    detail_context: 'context',
    detail_quant: 'quant',
    detail_size: 'size',
    detail_state: 'state',
    copy_id: 'Copy id',
    copied: 'Copied',
    copy_hint: 'Press Ctrl+C',
    close: 'Close',

    backends_lede: 'Each entry in hub.json, what it holds and what it may load before it has to evict.',
    b_models: 'models',
    b_budget: 'budget',
    b_nocap: 'no cap',
    b_local: 'local',
    b_remote: 'remote',
    b_none: 'No model listed: unreachable or empty.',
    b_empty: 'No backend answered. Check hub.json and the modelmux log.',

    b_add: 'Add backend',
    b_new: 'New backend',
    b_edit_title: 'Edit %s',
    b_edit: 'Edit',
    b_test: 'Test',
    b_delete: 'Delete',
    b_delete_confirm: 'Confirm delete',
    b_save: 'Save',
    b_saving: 'saving…',
    b_cancel: 'Cancel',
    b_saved: 'Saved: %s',
    b_deleted: 'Deleted: %s',
    b_form_note: 'Optional fields may stay empty; a value the hub does not accept comes back with its reason.',
    b_kind: 'kind',
    b_kind_ollama: 'ollama',
    b_kind_llamacpp: 'llamacpp',
    b_kind_node: 'node',
    b_kind_anthropic: 'anthropic',
    b_kind_google: 'google',
    b_name: 'name',
    b_name_ph: 'name, e.g. gpu',
    b_name_locked: 'name is the identity of the entry, so it cannot change while editing',
    b_base_url: 'base_url',
    b_prefix: 'prefix',
    b_key_env: 'key_env',
    b_version: 'version',
    b_max_tokens: 'max_tokens',
    b_binary: 'binary',
    b_idle_timeout: 'idle_timeout',
    b_start_timeout: 'start_timeout',
    b_budget_mb: 'budget_mb',
    b_idle_ph: '15m',
    b_start_ph: '2m',
    b_models_list: 'models (comma or newline separated)',
    b_add_row: 'Add model',
    b_remove_row: 'Remove',
    b_row: 'model %s',
    b_model_id: 'id',
    b_path: 'path',
    b_port: 'port',
    b_ctx: 'ctx',
    b_ngl: 'ngl',
    b_ram_mb: 'ram_mb',
    b_args: 'args (one per line)',
    b_testing: 'testing…',
    b_test_ok: 'answered in %s ms · models: %s',
    b_test_fail: 'Test failed: ',
    b_test_config: 'The entry is valid and its key is set in the server environment · models: %s — the provider was not contacted',
    b_no_config: 'This hub was started without a config file, so it cannot be edited here.',
    b_no_scope: 'This key has no admin scope, so it cannot edit the hub from here.',
    b_load_fail: 'Could not read the configuration: %s',
    b_need_name: 'name cannot be empty',
    b_need_number: '%s must be a whole number',
    b_fail_status: 'The hub answered %s',
    b_local_fail: 'The request did not leave the browser: ',
    b_last_backend: 'This is the last backend: removing it would leave the hub with nothing to serve.',
    b_no_such_backend: 'That backend is already gone; the page will show what is left.',

    routes_lede: 'A model a client asks for, the candidates that can serve it in order, and what may move a request along.',
    r_never: 'never falls back',
    r_on: 'on: ',
    r_remote_note: 'A chip outlined in warning colour is served by a backend that lives off this machine.',
    r_empty: 'No routes configured: every model id goes to the one backend that serves it.',

    try_lede: 'Send one question through the hub exactly as a client would, and see which backend answered.',
    try_send: 'Send',
    try_prompt: 'say ok',
    try_not_sent: 'not sent yet',
    try_waiting: 'waiting for the first token…',
    try_answered: 'answered by %s · %s ms',
    try_local_fail: 'The request did not leave the browser: ',
    try_default: 'The hub answered %s.',
    try_no_chat: 'No model here answers chat; add one on the Backends page.',
    err_400: 'The request was refused as unsupported.',
    err_401: 'The key was refused. Paste a valid one above.',
    err_403: 'That key may not reach the backend serving this model.',
    err_404: 'No backend serves that model.',
    err_429: 'This key is over its requests a minute, or over its daily remote budget. Try again shortly.',
    err_502: 'A backend did not answer. See the modelmux log.',
    err_503: 'The model does not fit in that backend memory budget.',
  },

  th: {
    _name: 'ไทย',
    nav_overview: 'ภาพรวม',
    nav_models: 'โมเดล',
    nav_backends: 'Backends',
    nav_routes: 'เส้นทาง',
    nav_try: 'ทดลอง',
    key_placeholder: 'คีย์',
    key_aria: 'คีย์ bearer',
    forget: 'ลืม',
    lang_aria: 'ภาษา',
    theme_to_dark: 'มืด',
    theme_to_light: 'สว่าง',
    banner_key: 'ต้องใส่คีย์ก่อน — วางคีย์ด้านบน เก็บไว้เฉพาะแท็บนี้ และใช้กับทุกคำขอ',
    banner_unreachable: 'ติดต่อฮับไม่ได้: ',
    banner_state: 'ฮับตอบ %s สำหรับ state',

    ov_lede: 'ปลายทางเดียวแบบ OpenAI ที่อยู่หน้าทุกโมเดลซึ่งเครื่องนี้เข้าถึงได้',
    ov_version: 'เวอร์ชัน',
    ov_host: 'เครื่อง',
    ov_uptime: 'ทำงานมา',
    ov_models: 'โมเดล',
    ov_backends: 'backend',
    ov_loaded: 'โหลดอยู่',
    ov_memory: 'หน่วยความจำ',
    ov_no_budget: 'ยังไม่มี backend ประกาศงบหน่วยความจำ ทุกโมเดลจึงอยู่พร้อมกันได้',
    ov_conflicts: 'ชื่อชนกัน',
    ov_conflict_tail: 'ถูกให้บริการโดย %s และ %s; เฉพาะ %s เท่านั้นที่ตอบ',
    ov_wait_key: 'รอคีย์อยู่',

    models_lede: 'ทุกโมเดลที่ฮับนี้ให้บริการได้ คลิกแถวเพื่อดูรายละเอียด',
    col_model: 'โมเดล',
    col_backend: 'Backend',
    col_context: 'Context',
    col_quant: 'Quant',
    col_size: 'ขนาด',
    col_state: 'สถานะ',
    state_loaded: 'โหลดอยู่',
    state_idle: 'ว่าง',
    models_filter: 'กรองตาม id หรือ backend',
    models_none: 'ยังไม่มีโมเดลในลิสต์ ตรวจ hub.json และ log ของ modelmux',
    models_no_match: 'ไม่มีโมเดลที่ตรงกับคำกรอง',
    models_remote: 'remote',
    detail_backend: 'backend',
    detail_context: 'context',
    detail_quant: 'quant',
    detail_size: 'ขนาด',
    detail_state: 'สถานะ',
    copy_id: 'คัดลอก id',
    copied: 'คัดลอกแล้ว',
    copy_hint: 'กด Ctrl+C',
    close: 'ปิด',

    backends_lede: 'แต่ละรายการใน hub.json สิ่งที่ถืออยู่ และสิ่งที่โหลดได้ก่อนต้อง evict',
    b_models: 'โมเดล',
    b_budget: 'งบหน่วยความจำ',
    b_nocap: 'ไม่จำกัด',
    b_local: 'local',
    b_remote: 'remote',
    b_none: 'ไม่มีโมเดลในลิสต์: ติดต่อไม่ได้หรือว่างเปล่า',
    b_empty: 'ไม่มี backend ตอบเลย ตรวจ hub.json และ log ของ modelmux',

    b_add: 'เพิ่ม backend',
    b_new: 'backend ใหม่',
    b_edit_title: 'แก้ไข %s',
    b_edit: 'แก้ไข',
    b_test: 'ทดสอบ',
    b_delete: 'ลบ',
    b_delete_confirm: 'ยืนยันลบ',
    b_save: 'บันทึก',
    b_saving: 'กำลังบันทึก…',
    b_cancel: 'ยกเลิก',
    b_saved: 'บันทึกแล้ว: %s',
    b_deleted: 'ลบแล้ว: %s',
    b_form_note: 'ช่องที่ไม่บังคับเว้นว่างได้ ถ้าค่าไหนไม่ถูก ฮับจะบอกเหตุผลกลับมา',
    b_kind: 'ชนิด',
    b_kind_ollama: 'ollama',
    b_kind_llamacpp: 'llamacpp',
    b_kind_node: 'node',
    b_kind_anthropic: 'anthropic',
    b_kind_google: 'google',
    b_name: 'name',
    b_name_ph: 'ชื่อ backend เช่น gpu',
    b_name_locked: 'name คือตัวระบุของรายการนี้ จึงแก้ตอนแก้ไขไม่ได้',
    b_base_url: 'base_url',
    b_prefix: 'prefix',
    b_key_env: 'key_env',
    b_version: 'version',
    b_max_tokens: 'max_tokens',
    b_binary: 'binary',
    b_idle_timeout: 'idle_timeout',
    b_start_timeout: 'start_timeout',
    b_budget_mb: 'budget_mb',
    b_idle_ph: '15m',
    b_start_ph: '2m',
    b_models_list: 'models (คั่นด้วยจุลภาคหรือขึ้นบรรทัดใหม่)',
    b_add_row: 'เพิ่มโมเดล',
    b_remove_row: 'ลบแถว',
    b_row: 'โมเดลที่ %s',
    b_model_id: 'id',
    b_path: 'path',
    b_port: 'port',
    b_ctx: 'ctx',
    b_ngl: 'ngl',
    b_ram_mb: 'ram_mb',
    b_args: 'args (หนึ่งบรรทัดต่อหนึ่งอาร์กิวเมนต์)',
    b_testing: 'กำลังทดสอบ…',
    b_test_ok: 'ตอบใน %s ms · โมเดล: %s',
    b_test_fail: 'ทดสอบไม่ผ่าน: ',
    b_test_config: 'รายการนี้ถูกต้อง และคีย์อยู่ใน environment ของเซิร์ฟเวอร์แล้ว · โมเดล: %s — ไม่ได้ติดต่อผู้ให้บริการ',
    b_no_config: 'ฮับนี้เริ่มมาโดยไม่มีไฟล์ config จึงแก้ไขจากหน้านี้ไม่ได้',
    b_no_scope: 'คีย์นี้ไม่มีสิทธิ์ admin จึงแก้ไขฮับจากหน้านี้ไม่ได้',
    b_load_fail: 'อ่าน config ไม่ได้: %s',
    b_need_name: 'name ว่างไม่ได้',
    b_need_number: '%s ต้องเป็นจำนวนเต็ม',
    b_fail_status: 'ฮับตอบ %s',
    b_local_fail: 'คำขอไม่ออกจากเบราว์เซอร์: ',
    b_last_backend: 'ตัวนี้เป็น backend ตัวสุดท้าย ลบแล้วฮับจะไม่เหลืออะไรให้บริการ',
    b_no_such_backend: 'backend ตัวนั้นถูกลบไปแล้ว หน้านี้จะแสดงสิ่งที่เหลือให้',

    routes_lede: 'ชื่อโมเดลที่ client ขอ ลำดับผู้ให้บริการที่รับได้ และอะไรทำให้คำขอถูกส่งต่อไป',
    r_never: 'ไม่สลับเอง',
    r_on: 'เมื่อ: ',
    r_remote_note: 'chip ที่มีกรอบสีเตือนคือผู้ให้บริการที่อยู่นอกเครื่องนี้',
    r_empty: 'ยังไม่มี route: ทุกชื่อโมเดลวิ่งไปยัง backend เดียวที่ให้บริการมัน',

    try_lede: 'ส่งคำถามหนึ่งข้อผ่านฮับเหมือนที่ client ทำ แล้วดูว่า backend ไหนตอบ',
    try_send: 'ส่ง',
    try_prompt: 'say ok',
    try_not_sent: 'ยังไม่ได้ส่ง',
    try_waiting: 'รอ token แรก…',
    try_answered: 'ตอบโดย %s · %s ms',
    try_local_fail: 'คำขอไม่ออกจากเบราว์เซอร์: ',
    try_default: 'ฮับตอบ %s',
    try_no_chat: 'ยังไม่มีโมเดลที่ตอบแชทได้ — เพิ่มได้ที่หน้า Backends',
    err_400: 'คำขอถูกปฏิเสธว่าไม่รองรับ',
    err_401: 'คีย์ไม่ถูกต้อง ใส่คีย์ใหม่ด้านบน',
    err_403: 'คีย์นี้แตะ backend ที่ให้บริการโมเดลนี้ไม่ได้',
    err_404: 'ไม่มี backend ไหนให้บริการโมเดลนี้',
    err_429: 'คีย์นี้เกินโควตาต่อนาที หรือเกินเพดานรายวันของ backend ระยะไกล ลองใหม่ภายหลัง',
    err_502: 'backend ไม่ตอบ ดู log ของ modelmux',
    err_503: 'โมเดลไม่พอดีกับงบหน่วยความจำของ backend นั้น',
  },
};

const STORE = 'modelmux.lang';
const FALLBACK = 'en';

export function locales() {
  return Object.keys(STRINGS).map((code) => ({ code, name: STRINGS[code]._name || code }));
}

function known(code) {
  return Object.prototype.hasOwnProperty.call(STRINGS, code);
}

// A first visit follows the browser; a choice made once is remembered and wins.
function initialLang() {
  const stored = localStorage.getItem(STORE);
  if (stored && known(stored)) return stored;
  const tags = navigator.languages || [navigator.language || FALLBACK];
  for (const tag of tags) {
    const code = String(tag).toLowerCase().split('-')[0];
    if (known(code)) return code;
  }
  return FALLBACK;
}

let current = initialLang();

export function getLang() {
  return current;
}

export function setLang(code) {
  if (!known(code)) return;
  current = code;
  localStorage.setItem(STORE, code);
}

// t falls back to English so a key written for one language and forgotten in
// another shows words instead of a blank or a raw key.
export function t(key, ...args) {
  let text = STRINGS[current][key];
  if (text === undefined) text = STRINGS[FALLBACK][key];
  if (text === undefined) return key;
  return args.reduce((acc, value) => acc.replace('%s', value), text);
}

// stringGaps lists keys a language has not translated yet. The page falls back
// to English for them, and this makes the gap countable instead of silent.
export function stringGaps() {
  const out = {};
  for (const code of Object.keys(STRINGS)) {
    const missing = Object.keys(STRINGS[FALLBACK]).filter((k) => k !== '_name' && STRINGS[code][k] === undefined);
    if (missing.length) out[code] = missing;
  }
  return out;
}

export function pageTitle(key) {
  return 'modelmux · ' + t(key);
}
