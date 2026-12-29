import test from 'node:test';
import assert from 'node:assert/strict';
import { catalogEdition } from '../plugin-packages/v1/z-library-1.1.0.mjs';

test('shelf identifies modern and legacy book pages independently of title', () => {
  const code = '/book/Ab12Xy34Cd/';
  assert.equal(catalogEdition(code + 'city.html'), 'code-Ab12Xy34Cd');
  assert.equal(catalogEdition(code + encodeURIComponent('城市'.repeat(80)) + '.html'), 'code-Ab12Xy34Cd');
  assert.equal(catalogEdition('/book/123/abc/city.html'), '123');
  assert.equal(catalogEdition('/book/123/hash'), '123');
  assert.notEqual(catalogEdition('/book/1234567890/city.html'), catalogEdition('/book/1234567890/legacy'));
  assert.notEqual(catalogEdition(code + 'city.html'), catalogEdition(code.toLowerCase() + 'city.html'));
});

test('only a book page can become a shelf key', () => {
  for (const invalid of [
    undefined, '', '/dl/Ab12Xy34Cd', '/book/Ab12Xy34Cd', '/book/Ab12Xy34Cd/a/b.html',
    '/book/Ab12Xy34Cd/a%2Fb.html', '/book/Ab12Xy34Cd/a%5Cb.html', '/book/Ab12Xy34Cd/a.html?x=1',
    'https://example.invalid/book/Ab12Xy34Cd/a.html', '/book/123/', '/book/1/hash/name?x=1'
  ]) assert.equal(catalogEdition(invalid), undefined);
});
