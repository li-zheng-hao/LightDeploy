import assert from 'node:assert/strict';
import { test } from 'node:test';
import { DeploymentSession, initialPublishOptions } from './deploymentSession.ts';

function setup() {
  const requests = [];
  const streams = [];
  const logs = [];
  let ready;
  let reject;
  const session = new DeploymentSession({
    createTask: async () => 'isolated',
    publish: async (...args) => { requests.push(['publish', ...args]); },
    taskLogs: async () => ({
      events: [{ id: 1, message: '需要更新 1 个文件: app.dll' }], truncated: false, finished: true,
    }),
    connect(url, onMessage) {
      const stream = {
        url, lastEventID: 0, start() {}, stop() {}, reportGap() {},
        ensureConnected: () => new Promise((resolve, fail) => { ready = resolve; reject = fail; }),
        replay: (events) => events.forEach((event) => onMessage(event.message)),
      };
      streams.push(stream);
      return stream;
    },
    append: (line) => logs.push(line),
    clear: () => { logs.length = 0; },
    state() {},
  });
  session.open();
  return { session, requests, streams, logs, ready: () => ready(), reject: () => reject(new Error('日志连接未就绪')) };
}

const nextTick = () => new Promise(setImmediate);

test('start, stop, install and delete run without waiting for SSE readiness', async () => {
  const { session, requests } = setup();
  for (const operation of ['启动服务', '停止服务', '安装服务', '删除Windows/Linux服务']) {
    await session.runAction(operation, async () => { requests.push(operation); });
  }
  assert.deepEqual(requests, ['启动服务', '停止服务', '安装服务', '删除Windows/Linux服务']);
});

test('publish does not submit when log readiness fails', async () => {
  const { session, logs, requests, reject } = setup();
  const deployment = session.publish(1, [2], initialPublishOptions());
  await nextTick();
  reject();
  await deployment;
  assert.deepEqual(requests, []);
  assert.ok(logs.some((line) => line.includes('部署尚未提交')));
});

test('new publish options default to fast mode and full mode reaches the request', async () => {
  const { session, requests, ready } = setup();
  const options = initialPublishOptions();
  options.fastMode = false;
  assert.equal(initialPublishOptions().fastMode, true);
  const deployment = session.publish(1, [2], options);
  await nextTick();
  ready();
  await deployment;
  assert.deepEqual(requests, [['publish', 1, [2], '', false, false, 'isolated']]);
});

test('publish awaits readiness, replays the finished snapshot and restores global logs', async () => {
  const { session, requests, streams, logs, ready } = setup();
  const deployment = session.publish(1, [2], initialPublishOptions());
  await nextTick();
  assert.equal(requests.length, 0);
  assert.equal(streams.at(-1).url, '/api/sse/connect?taskId=isolated');
  ready();
  await deployment;
  assert.equal(requests.length, 1);
  assert.ok(logs.includes('需要更新 1 个文件: app.dll'));
  assert.equal(streams.at(-1).url, '/api/sse/connect');
});
