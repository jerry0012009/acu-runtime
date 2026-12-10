const { test } = require('node:test');
const assert = require('node:assert/strict');
require('../web/price-comparison.js');

test('multipliers display exactly three decimal places without rounding prices', () => {
  assert.equal(globalThis.acuFormatPriceMultiplier(0.07), '0.070×');
  assert.equal(globalThis.acuFormatPriceMultiplier(0.014836795), '0.015×');
  assert.equal(globalThis.acuFormatPriceMultiplier(1), '1.000×');
  assert.equal(globalThis.acuFormatPriceMultiplier(undefined), '—');
});

const reference = { input_cny_per_million: 67.4, output_cny_per_million: 337, source_name: 'Public USD reference', fx_cny_per_usd: 6.74 };
test('real-spend multiplier ignores the credit multiplier and compares actual CNY prices', () => {
  const result = globalThis.acuPriceComparison({ payable: { input_cny_per_million: 2, output_cny_per_million: 10, model_multiplier: '0.1' }, comparison_reference: reference });
  assert(Math.abs(result.standard - 0.02967359050445104) < 1e-12);
});
test('different component discounts are reported separately instead of inventing one multiplier', () => {
  const result = globalThis.acuPriceComparison({ payable: { input_cny_per_million: 2, output_cny_per_million: 20 }, comparison_reference: reference });
  assert.equal(result.standard, undefined);
  assert.equal(result.input, 2 / 67.4);
  assert.equal(result.output, 20 / 337);
});
test('long-context comparison uses both long-context tariffs at the same boundary', () => {
  const result = globalThis.acuPriceComparison({ payable: { input_cny_per_million: 2, output_cny_per_million: 10, context_tiers: { thresholdTokens: 272000, longContext: { inputPricePerMillion: 4, outputPricePerMillion: 15 } } }, comparison_reference: { ...reference, context_tiers: { thresholdTokens: 272000, longContext: { inputPricePerMillion: 134.8, outputPricePerMillion: 505.5 } } } });
  assert(Math.abs(result.long - result.standard) < 1e-12);
});
test('missing public references and invalid values never fall back to profile multipliers', () => {
  for (const value of [undefined, null, '', -1, Infinity, NaN]) {
    const result = globalThis.acuPriceComparison({ payable: { input_cny_per_million: value, output_cny_per_million: 10, model_multiplier: '0.1' }, comparison_reference: reference });
    assert.equal(result.standard, undefined);
  }
  assert.equal(globalThis.acuPriceComparison({ payable: { model_multiplier: '0.1' } }).standard, undefined);
});

test('media multiplier divides the payable CNY by the same-unit official USD rate converted at reference FX', () => {
  const ref = { unit: 'second', basis: 'video_480p', model: 'Grok Imagine Video', output_usd: 0.05, fx_cny_per_usd: 7.2912 / 1.0957 };
  const rate = { unit: 'second', output_cny: 0.0125, official_reference: ref };
  const compare = globalThis.acuMediaPriceComparison;
  assert.equal(globalThis.acuFormatPriceMultiplier(compare(rate).multiplier), '0.038×');
  assert.equal(compare({ ...rate, output_cny: 0 }).multiplier, 0);
  for (const invalid of [{ unit: 'image' }, { basis: 'standard_image' }, { output_usd: 0 }, { fx_cny_per_usd: Infinity }, { model: '' }]) {
    assert.equal(compare({ ...rate, official_reference: { ...ref, ...invalid } }), undefined);
  }
  assert.equal(compare({ ...rate, official_reference: undefined }), undefined);
});

test('Opus 5.5 shows the canonical price once and is searchable by either spelling', () => {
  const canonical = { model_name: 'claude-opus-5-5', display_name: 'Claude Opus 5.5', payable: { output_cny_per_million: 9.436 } };
  const alias = { model_name: 'claude-opus-5.5', payable: { output_cny_per_million: 22.5 } };
  const fast = { model_name: 'claude-opus-5-5-fast' };
  const rows = globalThis.acuPriceCatalogRows;
  assert.deepEqual(rows([alias, fast, canonical], ''), [fast, canonical]);
  assert.deepEqual(rows([canonical, alias], '  CLAUDE-OPUS-5.5 '), [canonical]);
  assert.deepEqual(rows([alias, canonical], 'claude-opus-5-5'), [canonical]);
  assert.deepEqual(rows([alias], ''), [alias]);
  assert.equal(alias.payable.output_cny_per_million, 22.5);
});

test('flat ACU rates can be compared to each official tier without inventing a surcharge', () => {
  const ref = { ...reference, context_tiers: { thresholdTokens: 200000, longContext: { inputPricePerMillion: 134.8, outputPricePerMillion: 505.5 } } };
  const payable = { input_cny_per_million: 2, output_cny_per_million: 10 };
  const result = globalThis.acuPriceComparison({ payable, comparison_reference: ref });
  assert.equal(result.longThreshold, 200000);
  assert.equal(result.longInput, 2 / 134.8);
  assert.equal(result.longOutput, 10 / 505.5);
  assert.equal(result.long, undefined);
  assert.equal(globalThis.acuPriceComparison({ payable: { ...payable, context_tiers: { thresholdTokens: 272000 } }, comparison_reference: ref }).longInput, undefined);
});

test('official links come from published provenance and do not accept executable URLs', () => {
  const source = globalThis.acuPriceSourceURL;
  assert.equal(source('https://platform.claude.com/docs/en/about-claude/pricing; Text tariff'), 'https://platform.claude.com/docs/en/about-claude/pricing');
  assert.equal(source('javascript:alert(1)'), '');
  assert.equal(source('https://user@platform.claude.com/'), '');
});

test('model picker uses a two-decimal static official ratio, not the settlement multiplier', () => {
  const label = globalThis.acuPickerPrice;
  const comparison_reference = { ...reference, source_type: 'official' };
  const payable = { input_cny_per_million: 3.37, output_cny_per_million: 16.85, model_multiplier: '2.5' };
  const model = { model_name: 'fixture', payable, comparison_reference };
  assert.equal(label(model), 'x0.05');
  assert.equal(label({ ...model, model_name: 'acu-auto' }), '');
  assert.equal(label({ ...model, comparison_reference: { ...reference, source_type: 'platform' } }), '');
  assert.equal(label({ ...model, payable: { ...payable, output_cny_per_million: 12 } }), '');
  assert.equal(label({ ...model, payable: { ...payable, context_tiers: { thresholdTokens: 100 } } }), '');
  const contextTiers = { thresholdTokens: 100, longContext: { inputPricePerMillion: 134.8, outputPricePerMillion: 674 } };
  const tiered = { ...model, comparison_reference: { ...comparison_reference, context_tiers: contextTiers } };
  assert.equal(label(tiered), '');
  assert.equal(label({ ...tiered, payable: { ...payable, context_tiers: { ...contextTiers, longContext: { inputPricePerMillion: 6.74, outputPricePerMillion: 33.7 } } } }), 'x0.05');
  assert.equal(label({ ...model, payable: { input_cny_per_million: 0.0674, output_cny_per_million: 0.337 } }), '<x0.01');
});

test('picker media ratios preserve approximation and require matching units', () => {
  const label = globalThis.acuPickerPrice;
  const media = { unit: 'image', output_cny: 0.054, official_reference: { unit: 'image', model: 'Image', basis: 'image_medium_1k', output_usd: 0.1, fx_cny_per_usd: 6.75, estimated: true } };
  assert.equal(label({ media_pricing: media }), '≈x0.08');
  assert.equal(label({ media_pricing: { ...media, unit: 'second' } }), '');
});

test('model categories recognize open weights, providers and media endpoints', () => {
  assert.deepEqual(globalThis.acuPriceModelCategories({
    model_name: 'deepseek-v4-flash',
    supported_endpoint_types: ['openai']
  }), {
    open_source: true, overseas: false, image: false, video: false, embedding: false,
    openai: false, claude: false, gemini: false, grok: false
  });
  assert.equal(globalThis.acuPriceModelCategories({ model_name: 'gpt-image-2', supported_endpoint_types: ['image-generation'] }).image, true);
  assert.equal(globalThis.acuPriceModelCategories({ model_name: 'grok-imagine-video', supported_endpoint_types: ['openai-video'] }).video, true);
  assert.equal(globalThis.acuPriceModelCategories({ model_name: 'claude-sonnet-5' }).claude, true);
  assert.equal(globalThis.acuPriceModelCategories({ model_name: 'gemini-4-argon' }).gemini, true);
  assert.equal(globalThis.acuPriceModelCategories({ model_name: 'gpt-6-sol' }).openai, true);
  assert.equal(globalThis.acuPriceModelCategories({ model_name: 'gpt-6-sol' }).overseas, true);
  assert.equal(globalThis.acuPriceModelCategories({ model_name: 'tencent-hy4' }).overseas, false);
});

test('price filters combine dimensions and allow multiple selections within one dimension', () => {
  const models = [
    { model_name: 'deepseek-v4-flash' },
    { model_name: 'gpt-image-2', supported_endpoint_types: ['image-generation'] },
    { model_name: 'gemini-4-argon' },
    { model_name: 'claude-sonnet-5' },
    { model_name: 'grok-imagine-video', supported_endpoint_types: ['openai-video'] }
  ];
  const filter = globalThis.acuFilterPriceModels;
  assert.deepEqual(filter(models, ['claude', 'gemini']).map(model => model.model_name), ['gemini-4-argon', 'claude-sonnet-5']);
  assert.deepEqual(filter(models, ['grok', 'video']).map(model => model.model_name), ['grok-imagine-video']);
  assert.deepEqual(filter(models, ['open_source', 'image']).map(model => model.model_name), []);
  assert.deepEqual(filter(models, []).map(model => model.model_name), models.map(model => model.model_name));
});

test('embedding prices remain visible with text and media filters', () => {
  const embedding = { model_name: 'text-embedding-3-small', supported_endpoint_types: ['embeddings'], payable: { input_cny_per_million: 0.0674 }, comparison_reference: { source_type: 'official', input_cny_per_million: 0.1348 } };
  assert.deepEqual(globalThis.acuFilterPriceModels([embedding], ['claude', 'image']), [embedding]);
  assert.equal(globalThis.acuPriceComparison(embedding).standard, 0.5);
});
