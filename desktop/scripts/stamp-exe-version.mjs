/**
 * Replace the Electron framework identity in the packaged executable's version resource.
 *
 * The portable package renames electron.exe to Relayloom.exe but, before this
 * script existed, kept Electron's embedded version resource: Windows Properties showed
 * ProductName=Electron, FileVersion/ProductVersion=44.10.0 (the Chromium framework
 * version) and OriginalFilename=electron.exe, which made a freshly rebuilt package look
 * like the old one to a person checking the file properties.
 *
 * Usage:
 *   node scripts/stamp-exe-version.mjs --exe <file.exe> --product "Relayloom"
 *        --description "Relayloom desktop workbench" --version 0.2.0
 *        --build-id <commit> [--development]
 *
 * FileVersion stays numeric (VS_FIXEDFILEINFO cannot carry text); the development
 * build identifier is carried by the ProductVersion string.
 */
import fs from 'node:fs';
import path from 'node:path';
import process from 'node:process';
import { NtExecutable, NtExecutableResource, Resource } from 'resedit';

function parseArgs(argv) {
  const args = { development: false };
  for (let i = 0; i < argv.length; i += 1) {
    const token = argv[i];
    if (!token.startsWith('--')) continue;
    const key = token.slice(2);
    if (key === 'development') {
      args.development = true;
      continue;
    }
    const value = argv[i + 1];
    if (value === undefined) throw new Error(`Missing value for --${key}`);
    args[key] = value;
    i += 1;
  }
  return args;
}

function numericVersion(version) {
  const parts = version.split('.').map((value) => Number.parseInt(value, 10));
  if (parts.length < 2 || parts.some((value) => !Number.isInteger(value) || value < 0 || value > 65535)) {
    throw new Error(`Unsupported version string: ${version}`);
  }
  while (parts.length < 4) parts.push(0);
  if (parts.length > 4) throw new Error(`Version has more than four components: ${version}`);
  return parts.join('.');
}

const args = parseArgs(process.argv.slice(2));
for (const required of ['exe', 'product', 'version']) {
  if (!args[required]) throw new Error(`--${required} is required`);
}
const exePath = path.resolve(args.exe);
const fileVersion = numericVersion(args.version);
const buildId = args['build-id'] ?? '';
const displayVersion = args.development && buildId ? `${args.version}-dev+${buildId}` : args.version;

const buffer = fs.readFileSync(exePath);
const executable = NtExecutable.from(buffer, { ignoreCert: true });
const resources = NtExecutableResource.from(executable);

const [versionInfo] = Resource.VersionInfo.fromEntries(resources.entries);
if (!versionInfo) throw new Error('Packaged executable has no version resource to update');

const languages = versionInfo.getAllLanguagesForStringValues();
const language = languages[0] ?? { lang: 1033, codepage: 1200 };

versionInfo.setFileVersion(fileVersion, Number(language.lang));
versionInfo.setProductVersion(fileVersion, Number(language.lang));
versionInfo.setStringValues(language, {
  CompanyName: '',
  FileDescription: args.description ?? args.product,
  FileVersion: fileVersion,
  InternalName: path.basename(exePath, path.extname(exePath)),
  LegalCopyright: '',
  OriginalFilename: path.basename(exePath),
  ProductName: args.product,
  ProductVersion: displayVersion,
});
versionInfo.outputToResourceEntries(resources.entries);
resources.outputResource(executable);
const stamped = Buffer.from(executable.generate());
fs.writeFileSync(exePath, stamped);

// Read the written file back so the build fails here, not in a later manual check,
// if the resource did not land.
const reread = NtExecutableResource.from(NtExecutable.from(fs.readFileSync(exePath), { ignoreCert: true }));
const [check] = Resource.VersionInfo.fromEntries(reread.entries);
const values = check.getStringValues(language);
if (values.ProductName !== args.product || values.ProductVersion !== displayVersion || values.FileVersion !== fileVersion) {
  throw new Error(`Version resource readback mismatch: ${JSON.stringify(values)}`);
}
console.log(JSON.stringify({
  exe: path.basename(exePath),
  bytes: stamped.length,
  ProductName: values.ProductName,
  ProductVersion: values.ProductVersion,
  FileVersion: values.FileVersion,
  FileDescription: values.FileDescription,
  OriginalFilename: values.OriginalFilename,
}));
