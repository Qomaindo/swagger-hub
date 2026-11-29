// Public page of a shared response (/s/<token>). The server renders everything but the body,
// which gets the usual JSON viewer.

import { boot } from '../api.js';
import { renderJson } from '../json-view.js';

const share = boot().share || {};
const slot = document.getElementById('share-body');

if (slot && share.body) {
  let view = null;
  if (share.body_is_json) {
    try {
      view = renderJson(JSON.parse(share.body), { title: 'Response body', raw: share.body, maxHeight: 'max-h-[70vh]' });
    } catch {
      view = null;
    }
  }
  slot.replaceChildren(view || renderJson(share.body, { title: 'Response body', maxHeight: 'max-h-[70vh]' }));
}
