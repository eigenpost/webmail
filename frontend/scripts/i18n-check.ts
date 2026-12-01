// Compares every language's phrase files with English: the webmail's and the shared ones in
// packages/i18n, one language's area read as one even when split between the two.
//
// Fails on what would break or mislead at run time: keys English doesn't have,
// placeholders that differ from English, plural forms the language never uses,
// files English doesn't have, keys outside their file's area. Lists missing
// phrases; those only fail with --complete, since a language may ship partly
// translated and fall back to English.
//
// Run with `pnpm --filter frontend i18n:check [--complete]`.

import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

const SOURCE = "en";
const PLURAL_SUFFIX = /_(zero|one|two|few|many|other)$/;
const PLACEHOLDER = /\{\{\s*([^}\s,]+)[^}]*\}\}/g;

type Phrases = Map<string, string>;
// area (file name without .json) → its phrases
type Language = Map<string, Phrases>;

interface Report {
  errors: string[];
  missing: string[];
}

const localesDirs = [
  fileURLToPath(new URL("../src/i18n/locales/", import.meta.url)),
  fileURLToPath(new URL("../../packages/i18n/locales/", import.meta.url)),
  // The admin app's own phrases, in the same languages.
  fileURLToPath(new URL("../../admin/src/i18n/locales/", import.meta.url)),
];
const complete = process.argv.includes("--complete");

function readLanguage(code: string, errors: string[]): Language {
  const language: Language = new Map();
  for (const localesDir of localesDirs) {
    const dir = join(localesDir, code);
    if (!existsSync(dir)) continue;
    for (const file of readdirSync(dir).sort()) {
      if (!file.endsWith(".json")) continue;
      const area = file.slice(0, -".json".length);
      const where = `${code}/${file}`;
      let parsed: unknown;
      try {
        parsed = JSON.parse(readFileSync(join(dir, file), "utf8"));
      } catch (err) {
        errors.push(`${where}: not valid JSON (${err instanceof Error ? err.message : String(err)})`);
        continue;
      }
      if (parsed === null || typeof parsed !== "object" || Array.isArray(parsed)) {
        errors.push(`${where}: must be one object of flat keys`);
        continue;
      }
      const phrases: Phrases = language.get(area) ?? new Map();
      for (const [key, value] of Object.entries(parsed)) {
        if (typeof value !== "string") {
          errors.push(`${where}: ${key} is not a string`);
          continue;
        }
        if (phrases.has(key)) errors.push(`${where}: ${key} is in both the webmail's and the shared files`);
        phrases.set(key, value);
      }
      language.set(area, phrases);
    }
  }
  return language;
}

function baseOf(key: string): string {
  return key.replace(PLURAL_SUFFIX, "");
}

function categoryOf(key: string): string | undefined {
  return PLURAL_SUFFIX.exec(key)?.[1];
}

function placeholders(values: Iterable<string>): string[] {
  const names = new Set<string>();
  for (const value of values) {
    for (const match of value.matchAll(PLACEHOLDER)) names.add(match[1]);
  }
  return [...names].sort();
}

// base key → every form of it in one file (one entry for a plain phrase)
function groupByBase(phrases: Phrases): Map<string, Map<string, string>> {
  const groups = new Map<string, Map<string, string>>();
  for (const [key, value] of phrases) {
    const base = baseOf(key);
    let forms = groups.get(base);
    if (!forms) {
      forms = new Map();
      groups.set(base, forms);
    }
    forms.set(key, value);
  }
  return groups;
}

function isPlural(forms: Map<string, string>): boolean {
  for (const key of forms.keys()) if (categoryOf(key) !== undefined) return true;
  return false;
}

function pluralCategories(code: string): string[] {
  return new Intl.PluralRules(code).resolvedOptions().pluralCategories;
}

// Checks that hold for every language, English included.
function checkShape(code: string, language: Language, report: Report): void {
  const categories = new Set(pluralCategories(code));
  const owner = new Map<string, string>();
  for (const [area, phrases] of language) {
    const where = `${code}/${area}.json`;
    for (const key of phrases.keys()) {
      if (!key.startsWith(`${area}.`)) {
        report.errors.push(`${where}: ${key} does not start with "${area}."`);
      }
      const other = owner.get(key);
      if (other !== undefined) {
        report.errors.push(`${where}: ${key} is also defined in ${code}/${other}.json`);
      } else {
        owner.set(key, area);
      }
      const category = categoryOf(key);
      if (category !== undefined && !categories.has(category)) {
        report.errors.push(`${where}: ${key} uses plural form "${category}", which ${code} doesn't have`);
      }
    }
    for (const [base, forms] of groupByBase(phrases)) {
      if (!isPlural(forms)) continue;
      if (forms.has(base)) {
        report.errors.push(`${where}: ${base} is both a plain and a plural phrase`);
      }
      for (const category of categories) {
        if (!forms.has(`${base}_${category}`)) report.missing.push(`${base}_${category}`);
      }
    }
  }
}

function compareWithSource(code: string, language: Language, source: Language, report: Report): void {
  for (const [area, phrases] of language) {
    const where = `${code}/${area}.json`;
    const sourcePhrases = source.get(area);
    if (!sourcePhrases) {
      report.errors.push(`${where}: English has no ${area}.json`);
      continue;
    }
    const sourceGroups = groupByBase(sourcePhrases);
    for (const [base, forms] of groupByBase(phrases)) {
      const sourceForms = sourceGroups.get(base);
      if (!sourceForms) {
        for (const key of forms.keys()) report.errors.push(`${where}: ${key} is not in English`);
        continue;
      }
      if (isPlural(forms) !== isPlural(sourceForms)) {
        const english = isPlural(sourceForms) ? "plural" : "plain";
        report.errors.push(`${where}: ${base} must be a ${english} phrase, as in English`);
        continue;
      }
      const want = placeholders(sourceForms.values());
      const got = placeholders(forms.values());
      if (want.join(",") !== got.join(",")) {
        report.errors.push(
          `${where}: ${base} has placeholders {${got.join(", ")}}, English has {${want.join(", ")}}`,
        );
      }
    }
  }

  // English phrases this language lacks. Plural forms it lacks for a phrase it
  // does have are already listed by checkShape.
  const categories = pluralCategories(code);
  for (const [area, sourcePhrases] of source) {
    const groups = groupByBase(language.get(area) ?? new Map());
    for (const [base, sourceForms] of groupByBase(sourcePhrases)) {
      if (groups.has(base)) continue;
      if (isPlural(sourceForms)) {
        for (const category of categories) report.missing.push(`${base}_${category}`);
      } else {
        report.missing.push(base);
      }
    }
  }
}

function main(): number {
  for (const localesDir of localesDirs) {
    if (!existsSync(localesDir)) {
      console.error(`no locales folder at ${localesDir}`);
      return 1;
    }
    if (!existsSync(join(localesDir, SOURCE))) {
      console.error(`no ${SOURCE} folder in ${localesDir}`);
      return 1;
    }
  }
  const codes = [
    ...new Set(
      localesDirs.flatMap((localesDir) =>
        readdirSync(localesDir).filter((name) => statSync(join(localesDir, name)).isDirectory()),
      ),
    ),
  ].sort();

  const sourceReport: Report = { errors: [], missing: [] };
  const source = readLanguage(SOURCE, sourceReport.errors);
  checkShape(SOURCE, source, sourceReport);
  // English is the reference, so a plural form it lacks is an error, not a gap.
  for (const key of sourceReport.missing) sourceReport.errors.push(`${SOURCE}: plural form ${key} is missing`);
  sourceReport.missing = [];

  const reports = new Map<string, Report>([[SOURCE, sourceReport]]);
  for (const code of codes) {
    if (code === SOURCE) continue;
    const report: Report = { errors: [], missing: [] };
    const language = readLanguage(code, report.errors);
    checkShape(code, language, report);
    compareWithSource(code, language, source, report);
    reports.set(code, report);
  }

  let failed = false;
  for (const [code, report] of reports) {
    const missing = [...new Set(report.missing)].sort();
    console.log(`${code}: ${report.errors.length} errors, ${missing.length} missing`);
    for (const error of report.errors) console.log(`  error: ${error}`);
    for (const key of missing) console.log(`  missing: ${key}`);
    if (report.errors.length > 0 || (complete && missing.length > 0)) failed = true;
  }
  if (codes.length === 1) console.log("only English so far");
  return failed ? 1 : 0;
}

process.exitCode = main();
