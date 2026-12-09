// Rules for what must not reach a browser (docs/THREAT_MODEL.md C15) and for
// keeping every string translatable (docs/SCOPE.md 6).

const rawProperties = new Set(['innerHTML', 'outerHTML']);
const rawCalls = new Set(['insertAdjacentHTML', 'write', 'writeln']);
const textAttributes = new Set(['title', 'alt', 'aria-label', 'placeholder', 'label']);
const hasLetter = /\p{L}/u;

const noRawHtml = {
  meta: { type: 'problem', schema: [], messages: { raw: 'Data from a server is never written as HTML.' } },
  create(context) {
    const report = (node) => context.report({ node, messageId: 'raw' });
    return {
      JSXAttribute(node) {
        if (node.name.name === 'dangerouslySetInnerHTML') report(node);
      },
      AssignmentExpression(node) {
        if (rawProperties.has(node.left.property?.name)) report(node);
      },
      CallExpression(node) {
        const { object, property } = node.callee;
        if (!rawCalls.has(property?.name)) return;
        if (property.name === 'insertAdjacentHTML' || object.name === 'document') report(node);
      },
    };
  },
};

// The literal value of a JSX attribute, or null when it is computed.
const literal = (attribute) => (attribute?.value?.type === 'Literal' ? String(attribute.value.value) : null);

// A link that stays in this tab and on this site needs nothing.
const local = (href) => href !== null && (href.startsWith('#') || (href.startsWith('/') && !href.startsWith('//')));

const safeLinks = {
  meta: {
    type: 'problem',
    schema: [],
    messages: { rel: 'A link that may leave the application needs rel="noreferrer noopener".' },
  },
  create(context) {
    return {
      JSXOpeningElement(node) {
        if (node.name.name !== 'a') return;
        const attribute = (name) => node.attributes.find((a) => a.name?.name === name);
        const spread = node.attributes.some((a) => a.type === 'JSXSpreadAttribute');
        const href = attribute('href');
        const newTab = attribute('target') !== undefined;
        if (!spread && !newTab && (href === undefined || local(literal(href)))) return;
        const rel = literal(attribute('rel'))?.split(/\s+/) ?? [];
        if (!rel.includes('noreferrer') || !rel.includes('noopener')) context.report({ node, messageId: 'rel' });
      },
    };
  },
};

const noInlineStyle = {
  meta: {
    type: 'problem',
    schema: [],
    messages: { style: 'The Content-Security-Policy allows no inline style; use a class.' },
  },
  create(context) {
    return {
      JSXAttribute(node) {
        if (node.name.name === 'style') context.report({ node, messageId: 'style' });
      },
    };
  },
};

const noLiteralText = {
  meta: { type: 'problem', schema: [], messages: { literal: 'Text shown to a person comes from t().' } },
  create(context) {
    const check = (node, value) => {
      if (typeof value === 'string' && hasLetter.test(value)) context.report({ node, messageId: 'literal' });
    };
    return {
      JSXText(node) {
        check(node, node.value);
      },
      JSXAttribute(node) {
        if (textAttributes.has(node.name.name)) check(node, node.value?.value ?? node.value?.expression?.value);
      },
      'JSXElement > JSXExpressionContainer > Literal'(node) {
        check(node, node.value);
      },
    };
  },
};

export default {
  meta: { name: 'tallyfin' },
  rules: {
    'no-raw-html': noRawHtml,
    'safe-links': safeLinks,
    'no-inline-style': noInlineStyle,
    'no-literal-text': noLiteralText,
  },
};
