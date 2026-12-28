# Traps of the Figma tools

Only what Figma's own `figma-use` skill does not say, or what bit us in spite of it. Its rules on auto-layout, sizing, fonts and pages apply as well.

## See what is in a file

Components of the DS file with their library keys (read only; checked 2026-12-28):

```js
const out = [];
for (const page of figma.root.children) {
  await page.loadAsync();
  for (const n of page.findAllWithCriteria({ types: ['COMPONENT', 'COMPONENT_SET'] })) {
    if (n.parent.type === 'COMPONENT_SET') continue;
    out.push(`${page.name} | ${n.name} | ${n.key} | ${n.type === 'COMPONENT_SET' ? n.children.length + ' variants, e.g. ' + n.children[0].name : 'single'}`);
  }
}
return out;
```

Tokens and styles with theirs:

```js
const vars = (await figma.variables.getLocalVariablesAsync()).map(v => `${v.name} | ${v.key}`);
const styles = [...await figma.getLocalTextStylesAsync(), ...await figma.getLocalEffectStylesAsync()].map(s => `${s.name} | ${s.key}`);
return { vars, styles };
```

## Reading

- From a link: the file key follows `/design/` (for a branch, the key after `/branch/`), and `node-id=44-2` becomes `44:2`.
- `get_metadata` finds a node by name, `get_screenshot` shows one, `get_design_context` is for turning a design into code.
- **`get_metadata` can list only `Cover`** for a file with many pages. Before you ask anybody anything, read `figma.root.children` with `use_figma`. If that shows only `Cover` too, the file really is empty, or the key is wrong. The Figma app doesn't have to be open (checked 2026-12-28).
- A large frame is more than one answer can hold. Ask for a node deeper down, or search the file that the tool saved the answer to.
- **A screenshot can be old.** The service keeps rendered images and rescales them. If a fix doesn't show, read the node's values and believe those, or change its size to force a new image. Image addresses expire quickly; ask again instead of retrying one.
- If Figma's tools are gone altogether, ask the owner to reconnect them (`/mcp`), or for a screenshot in the chat.

## Writing in several calls

- **One writing call per message.** Never send a write together with another write, or with the read that depends on it. Bursts have cost us the connection, and a session that resumed half-way ran calls again and left duplicates. `figma-use` allows parallel calls for separate pages: for reads that is fine.
- **Never type a node id you haven't read back.** Create the container, take its id from the answer, then fill it, or find it again by name.
- Return child counts, and compare them with what you meant to build.
- **After a lost connection or a resumed session, read the node first,** then decide whether to repeat. After an error, do what its `safeToRetryWithoutCanvasRead` says. Three failures of the same kind in a row: stop, and ask the owner to reconnect.

## A cloned paint keeps the wrong colour

`setBoundVariableForPaint` doesn't refresh the stored colour when the paint was already bound to the same variable, which is normal after `clone()`. Figma draws the stored colour, so a cream label comes out grey. Build the paint yourself:

```js
const v = variable.valuesByMode[lightModeId];
node.fills = [{ type: 'SOLID', visible: true, opacity: 1, blendMode: 'NORMAL', color: { r: v.r, g: v.g, b: v.b },
  boundVariables: { color: { type: 'VARIABLE_ALIAS', id: variable.id } } }];
```

**With an opacity below 1** this form loses the opacity. There, build the paint, pass it through `setBoundVariableForPaint`, assign the result and read `opacity` back. Changing a variable's value (`setValueForMode`) is safe: every bound paint follows.

Audit after each component. It finds paints whose stored colour differs from the token:

```js
const allVars = await figma.variables.getLocalVariablesAsync();
const allColls = await figma.variables.getLocalVariableCollectionsAsync();
const collById = new Map(allColls.map(c => [c.id, c]));
const varById = new Map();
for (const v of allVars) {
  if (v.resolvedType !== 'COLOR') continue;
  const coll = collById.get(v.variableCollectionId);
  const val = v.valuesByMode[coll.modes[0].modeId];
  if (val && 'r' in val) varById.set(v.id, { name: v.name, resolved: { r: val.r, g: val.g, b: val.b } });
  else if (val?.type === 'VARIABLE_ALIAS') {
    const aliased = allVars.find(x => x.id === val.id);
    const aliasedColl = collById.get(aliased.variableCollectionId);
    const aliasedVal = aliased.valuesByMode[aliasedColl.modes[0].modeId];
    if (aliasedVal && 'r' in aliasedVal) varById.set(v.id, { name: v.name + ' (→ ' + aliased.name + ')', resolved: { r: aliasedVal.r, g: aliasedVal.g, b: aliasedVal.b } });
  }
}
const EPS = 0.01;
const mismatches = [];
for (const page of figma.root.children) {
  await figma.setCurrentPageAsync(page);
  page.findAll(n => {
    for (const kind of ['fills', 'strokes']) {
      if (!(kind in n) || !Array.isArray(n[kind])) continue;
      n[kind].forEach((p, i) => {
        if (p?.type !== 'SOLID' || !p.boundVariables?.color) return;
        const meta = varById.get(p.boundVariables.color.id);
        if (!meta) return;
        const d = ['r','g','b'].map(k => Math.abs(p.color[k] - meta.resolved[k]));
        if (Math.max(...d) > EPS) mismatches.push({
          page: page.name, nodeId: n.id, nodeName: n.name, kind, varName: meta.name,
          cached: p.color, resolved: meta.resolved
        });
      });
    }
    return false;
  });
}
return { mismatchCount: mismatches.length, mismatches };
```

## White boxes in dark mode

`createAutoLayout()` and `createFrame()` give a white fill that isn't bound to anything. On paper nobody sees it; in dark mode it is a white box, and text on it looks washed out. Set `frame.fills = []` on everything that only holds other things. If text looks faint but its colour value is right, look for this. To clear a page, make `await figma.setCurrentPageAsync(await figma.getNodeByIdAsync('<page id>'))` the first line: every call starts on the file's first page. And look at what it would clear before you run it on a page others drew on:

```js
const inInstance = (n) => { let p = n.parent; while (p) { if (p.type === "INSTANCE") return true; p = p.parent; } return false; };
const isWhiteUnbound = (p) => p && p.type === "SOLID" && !(p.boundVariables && p.boundVariables.color)
  && p.color && p.color.r > 0.97 && p.color.g > 0.97 && p.color.b > 0.97;
let cleared = 0;
for (const n of figma.currentPage.findAllWithCriteria({ types: ["FRAME"] })) {
  if (inInstance(n)) continue;
  if (Array.isArray(n.fills) && n.fills.length && n.fills.every(isWhiteUnbound)) { try { n.fills = []; cleared++; } catch (e) {} }
}
return { cleared };
```

## Dark boards

Clone the light frame and switch the library's colour collection on the clone; nothing needs new colours:

```js
const variable = await figma.variables.getVariableByIdAsync(someNode.fills[0].boundVariables.color.id);
const coll = await figma.variables.getVariableCollectionByIdAsync(variable.variableCollectionId);
clone.setExplicitVariableModeForCollection(coll, coll.modes.find(m => m.name === 'Dark').modeId);
```

- What doesn't change colour isn't bound to a token: fix it.
- **Compare opacities with the light frame.** Half-transparent fills have come out solid.
- A dark frame often gets its mode from a frame around it, so a clone moved elsewhere turns light. Set the mode on the clone itself, not on a holder that also has captions.

## Variants

- **Pick a variant with `setProperties`, never by name.** A set with two axes has children called `Variant=Outline, Size=Medium`; a search for `Variant=Outline` finds nothing, and a fallback to the first child puts in the wrong one without an error.

  ```js
  const instance = set.defaultVariant.createInstance();
  const label = Object.keys(set.componentPropertyDefinitions).find(k => k.startsWith('Label'));   // names end in a hash, like Label#37:0
  instance.setProperties({ Variant: 'Outline', Size: 'Medium', [label]: 'Cancel' });
  ```
- **After a library update** existing instances keep the old version: `instance.swapComponent(await figma.importComponentByKeyAsync(main.key))` moves the outermost ones and keeps their overrides. Text styles: `importStyleByKeyAsync`, then `setTextStyleIdAsync`.

## Layout

- **An empty auto-layout frame is 100 by 100.** A table cell without content makes its whole row 100px tall. Don't create it, or give it a fixed height.
- **Changing `layoutMode` later resets the sizing.** A card set to FILL goes back to HUG, and growing children get width 0 and vanish. Create the frame in its final direction; otherwise set the sizing again and check the children's widths.
- A card inside a FILL section still hugs its content: set FILL on the card too, right after `appendChild`.
- In an auto-layout parent, `child.y += 72` does nothing and `appendChild` goes last: use `insertChild(index, node)`. The file mixes auto-layout and free placement, so read `layoutMode` before you move anything you didn't build.
- `node.query('[name=profile form]')` finds nothing when the name has a space: use `children.find(c => c.name === ...)`.

## Other

- `setSharedPluginData` doesn't work on a variable collection. Find collections and variables by name.
- **Real data in a drawing:** scripts have no `fetch`, and hold at most 50,000 characters. Make an SVG on this machine and send it with `upload_assets`; it arrives as layers that can be edited. Weight 500 arrives as Regular and 600 as Bold, so set the fonts again afterwards. The memory file `pattern_figma_svg_upload_for_data_drawings.md` has the steps.
- **A file in Drafts can't be published as a library.** It must be in a team project first.
