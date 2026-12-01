import { createReadStream } from 'node:fs';
import { stat } from 'node:fs/promises';
import { basename, resolve } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';

const {
  INPUT_ORIGIN: updateOrigin,
  INPUT_PROJECT: project,
  INPUT_UPLOAD_KEY: uploadKey,
  INPUT_TAG: tag,
  INPUT_ARTIFACT: artifact,
  INPUT_BUILD: build,
} = process.env;
const projectPattern = /^[a-z0-9](?:[a-z0-9-]{0,34}[a-z0-9])?$/;
const tagPattern = /^v(?:0|[1-9]\d{0,2})\.(?:0|[1-9]\d{0,2})\.(?:0|[1-9]\d{0,2})$/;
const origin = URL.parse(updateOrigin ?? '');
if (!origin || origin.protocol !== 'https:' || origin.username || origin.password ||
    ![origin.origin, origin.origin + '/'].includes(updateOrigin) ||
    !projectPattern.test(project ?? '') || !/^[A-Za-z0-9_-]{43}$/.test(uploadKey ?? '') ||
    !tagPattern.test(tag ?? '') || !artifact || (build && !/^[1-9]\d{0,9}$/.test(build))) {
  throw new Error('Invalid release tag, build, update origin, project, upload key, or artifact.');
}

const target = new URL(`/api/v1/projects/${project}/releases/${tag}`, origin);
const artifactPath = resolve(process.env.GITHUB_WORKSPACE || process.cwd(), artifact);
const file = await stat(artifactPath);
if (!file.isFile() || file.size < 1) throw new Error('Expected a non-empty artifact file.');

const headers = {
  authorization: `Bearer ${uploadKey}`,
  'content-type': 'application/octet-stream',
  'content-length': String(file.size),
  'x-artifact-filename': encodeURIComponent(basename(artifactPath)),
};
if (build) headers['x-release-build'] = build;

const { GITHUB_ACTIONS, GITHUB_SERVER_URL, GITHUB_REPOSITORY, GITHUB_RUN_ID, GITHUB_RUN_ATTEMPT, GITHUB_SHA } = process.env;
if (GITHUB_ACTIONS === 'true' && GITHUB_SERVER_URL === 'https://github.com' &&
    GITHUB_REPOSITORY && GITHUB_RUN_ID && GITHUB_RUN_ATTEMPT && GITHUB_SHA) {
  headers['x-github-repository'] = GITHUB_REPOSITORY;
  headers['x-github-run-id'] = GITHUB_RUN_ID;
  headers['x-github-run-attempt'] = GITHUB_RUN_ATTEMPT;
  headers['x-github-sha'] = GITHUB_SHA;
}

for (let attempt = 1; ; attempt += 1) {
  const body = createReadStream(artifactPath);
  let response;
  try {
    response = await fetch(target, {
      method: 'POST', headers, body, duplex: 'half',
      redirect: 'manual', signal: AbortSignal.timeout(240_000),
    });
  } catch {
    if (attempt >= 3) throw new Error('Could not reach the update service.');
  } finally {
    body.destroy();
  }
  if (response?.ok) {
    await response.body?.cancel();
    console.log(`Published ${tag} to ${project} (HTTP ${response.status}).`);
    break;
  }
  if (response) {
    const reader = response.body?.getReader();
    let code = '';
    try {
      const chunk = await reader?.read();
      if (chunk?.value && chunk.value.length <= 4096) {
        const error = JSON.parse(new TextDecoder().decode(chunk.value)).error;
        if (typeof error === 'string' && /^[a-z_]{1,48}$/.test(error)) code = ` / ${error}`;
      }
    } catch {
      // Status alone is enough when a proxy returns a non-JSON response.
    } finally {
      await reader?.cancel().catch(() => {});
    }
    if (attempt >= 3 || ![429, 502, 503, 504].includes(response.status)) {
      throw new Error(`Update service rejected the release (HTTP ${response.status}${code}).`);
    }
  }
  await delay(attempt * 5000);
}
