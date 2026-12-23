import { useLocale, type TextKey, type Messages } from './i18n'
import { useState } from 'react'
import { VodField, vodFields } from './VodFields'
import { Alert, App, Button, Drawer, Form, Input, InputNumber, Select, Space, Tabs, Typography } from 'antd'
import { MinusCircleOutlined, PlusOutlined, SendOutlined } from '@ant-design/icons'
import vod from '../../../docs/contract/vod.json'
import mps from '../../../docs/contract/mps.json'
import identity from '../../../docs/contract/identity.json'
import { isVod, service, pretty, useConsole, useQuery, type Row, type Action } from './api'

export type Edit = { action: Action; title: string; row?: Row }
type Field = { name: string; required?: boolean; doc?: string; type: { kind: string } }
type Definition = { name: string; doc: string; auth: string; request?: Field[] | null }
const actions: Definition[] = isVod ? vod.actions : mps.actions
const definitions: Definition[] = [...actions, ...identity.actions]
// The session adapter selects the owner, including when root manages another user's keys.
const fields = (action: string) =>
  (definitions.find((a) => a.name === action)?.request || []).filter(
    (f) => f.name !== 'UserId' || action === 'UpdateUser',
  )
const nested = (f: Field) => ['array', 'object', 'map'].includes(f.type.kind)
const titles: Record<string, TextKey> = {
  Name: 'name',
  Title: 'title',
  FileName: 'fileName',
  Description: 'description',
  Tags: 'tagsHint',
  CoverURL: 'coverUrl',
  CategoryId: 'category',
  ParentId: 'parent',
  CategoryName: 'categoryName',
  SortValue: 'sortOrder',
  TemplateGroupId: 'templateGroup',
  TranscodeTemplateList: 'outputs',
  IsDefault: 'defaultGroup',
  VideoId: 'videoId',
  SnapshotType: 'snapshotType',
  Count: 'snapshotCount',
  Interval: 'interval',
  CoverSnapshot: 'useCover',
  NormalSnapshotConfig: 'normalConfig',
  SpriteSnapshotConfig: 'spriteConfig',
  WatermarkData: 'watermarks',
  EncryptConfig: 'encryption',
  CallbackURL: 'callbackUrl',
  AuthKey: 'callbackKey',
  EventTypes: 'events',
  DomainName: 'playbackDomain',
  SourceType: 'originType',
  OriginAddress: 'originAddress',
  DomainStatus: 'domainStatus',
  ObjectPath: 'objectPath',
  ObjectType: 'objectType',
  DomainNames: 'domainNames',
  Functions: 'functions',
  UploadURLs: 'sourceVideos',
  State: 'status',
  CapabilityClass: 'workerType',
  MaxConcurrency: 'maxConcurrency',
  Container: 'container',
  Video: 'videoParams',
  Audio: 'audioParams',
  Watermarks: 'watermarks',
  TransConfig: 'transcodeConfig',
  MuxConfig: 'muxConfig',
  SnapshotConfig: 'snapshotConfig',
  WatermarkConfig: 'watermarkConfig',
  Topology: 'topology',
  Bucket: 'bucketName',
  Endpoint: 's3Endpoint',
  Region: 'region',
  Scope: 'scope',
  UserName: 'userName',
  NewUserName: 'newUserName',
  Role: 'accountType',
  PipelineId: 'pipeline',
  OutputBucket: 'outputBucket',
  OutputLocation: 'outputRegion',
  ClientRequestId: 'requestId',
  Priority: 'priority',
  UserData: 'userData',
  AnalysisConfig: 'analysisConfig',
  AccessKey: isVod ? 'playbackKey' : 'storageKey',
  SecretKey: 'storageSecret',
}
const jobs: Record<string, TextKey> = {
  SubmitJobs: 'transcode',
  SubmitSnapshotJob: 'snapshot',
  SubmitMediaInfoJob: 'mediaInfo',
  SubmitAnalysisJob: 'analysis',
}
const defaults: Row = {
  AddMediaWorkflow: { Topology: { Activities: { probe: { Type: 'MediaInfo' } }, Dependencies: {} } },
  AddTranscodeTemplate: {
    Container: { Format: 'mp4' },
    Video: { Codec: 'H.264', Bitrate: '1200' },
    Audio: { Codec: 'AAC', Bitrate: '128' },
  },
  AddSnapshotTemplate: { SnapshotConfig: { Type: 'normal', Count: 1, Format: 'jpg' } },
  AddWatermarkTemplate: {
    WatermarkConfig: { Type: 'Text', Content: 'OpenVaaS', Position: 'BottomRight', Opacity: 0.8 },
  },
  SubmitSnapshotJob: { SnapshotConfig: { OutputObject: 'screenshots/frame.jpg', Count: 1 } },
  SubmitJobs: { Outputs: [{}] },
  AddPipeline: { State: 'Active', MaxConcurrency: 0 },
  CreateAccessKey: { Scope: 'readonly' },
  CreateUser: { Role: 'user' },
  ...(isVod
    ? {
        SubmitSnapshotJob: { SnapshotType: 'Normal', Count: 1, CoverSnapshot: true },
        AddVodDomain: { SourceType: 'oss' },
        AddWatermark: {
          WatermarkConfig: { Type: 'Text', Content: 'OpenVaaS', Position: 'BottomRight', Opacity: 0.8 },
        },
        CreateTranscodeTemplateGroup: {
          TranscodeTemplateList: [
            {
              Definition: 'HD',
              Container: 'hls',
              AdjDarMethod: 'none',
              Video: { Codec: 'H.264', Width: 1280, Height: 720, Bitrate: '1800' },
              Audio: { Codec: 'AAC', Bitrate: '128' },
            },
          ],
        },
        RefreshVodObjectCaches: { ObjectType: 'File' },
        UploadMediaByURL: { UploadURLs: [{}] },
        BatchSetVodDomainConfigs: { Functions: [{ functionArgs: [{ argName: 'cors', argValue: 'on' }] }] },
      }
    : {}),
}
const secret = /secret|password|accesskey$|authkey|token/i

function initial(action: string, row?: Row) {
  const result = { ...defaults[action], ...row }
  if (row && /Update(Watermark|Snapshot)Template/.test(action)) {
    const config = Object.fromEntries(
      Object.entries(row).filter(
        ([k]) =>
          ![
            'Name',
            'Status',
            'CreateTime',
            'UpdateTime',
            'WatermarkTemplateId',
            'SnapshotTemplateId',
          ].includes(k),
      ),
    )
    result[action.includes('Snapshot') ? 'SnapshotConfig' : 'WatermarkConfig'] = config
  }
  if (isVod && action === 'UpdateVideoInfo') delete result.CoverURL
  if (isVod && action === 'SetMessageCallback') result.EventTypes ??= []
  if (action === 'SetMessageCallback') delete result.AuthKey
  if (action === 'UpdateUser') result.NewUserName = row?.UserName
  for (const f of fields(action)) {
    if (
      nested(f) &&
      result[f.name] != null &&
      !['NotifyConfig', 'Outputs'].includes(f.name) &&
      !(isVod && vodFields.includes(f.name))
    )
      result[f.name] = pretty(result[f.name])
  }
  if (action.endsWith('Pipeline')) result.Callback = row ? 'keep' : 'None'
  if (!isVod && action.startsWith('Submit')) result.ClientRequestId = crypto.randomUUID?.()
  return result
}
function parse(t: Messages, action: string, values: Row, explorer = false) {
  const result: Row = {}
  for (const f of fields(action)) {
    const value = values[f.name]
    const allowEmpty =
      isVod &&
      ['UpdateVideoInfo', 'UpdateImageInfo'].includes(action) &&
      ['Tags', 'Description'].includes(f.name)
    if (value == null || (value === '' && !allowEmpty)) continue
    if (nested(f) && typeof value === 'string') {
      const v = JSON.parse(value)
      if (v === null || typeof v !== 'object' || Array.isArray(v) !== (f.type.kind === 'array'))
        throw new Error(t.invalidType(f.name))
      result[f.name] = v
    } else result[f.name] = value
  }
  if (!explorer && values.Callback) {
    delete result.NotifyConfig
    if (values.Callback !== 'keep')
      result.NotifyConfig =
        values.Callback === 'None'
          ? { Type: 'None' }
          : { Type: 'Webhook', URL: values.URL, Secret: values.Secret, Events: values.Events }
  }
  return result
}

function Parameter({ f, explorer = false }: { f: Field; explorer?: boolean }) {
  const { t, options, required } = useLocale()
  const k = f.name
  const kind = f.type.kind
  const choices: Record<string, string[]> = {
    Scope: ['readonly', 'full'],
    Role: ['user', 'service'],
    State: ['Active', 'Paused'],
    ObjectType: ['File', 'Directory'],
    SourceType: ['oss', 'self'],
    DomainStatus: ['enabled', 'disabled'],
    SnapshotType: ['Normal', 'Sprite'],
  }
  const label = explorer ? k : titles[k] ? t[titles[k]] : k
  const input = nested(f) ? (
    <Input.TextArea
      className="code"
      autoSize={{ minRows: 3, maxRows: 16 }}
      placeholder={kind === 'array' ? '[ ]' : '{ }'}
    />
  ) : secret.test(k) ? (
    <Input.Password autoComplete="new-password" />
  ) : !explorer && choices[k] ? (
    <Select
      options={
        k === 'SnapshotType'
          ? [
              { value: 'Normal', label: t.normalSnapshot },
              { value: 'Sprite', label: t.labels.Sprite },
            ]
          : options(choices[k])
      }
    />
  ) : ['int', 'flexint', 'number'].includes(kind) ? (
    <InputNumber
      style={{ width: '100%' }}
      precision={kind === 'number' ? undefined : 0}
      min={0}
      max={k === 'Priority' ? 9 : undefined}
    />
  ) : kind === 'bool' ? (
    <Select
      allowClear
      options={[
        { label: 'true', value: true },
        { label: 'false', value: false },
      ]}
    />
  ) : (
    <Input
      placeholder={
        k === 'Endpoint' ? 'https://s3.example.com' : k === 'CapabilityClass' ? 'default' : undefined
      }
    />
  )
  return (
    <Form.Item
      name={k}
      label={label + (nested(f) ? ' · JSON' : '')}
      extra={!explorer && isVod && k === 'CoverURL' ? t.coverTip : undefined}
      tooltip={f.doc}
      rules={[
        ...(f.required || (!explorer && ['Topology', 'WatermarkConfig', 'SnapshotConfig'].includes(k))
          ? required
          : []),
        ...(nested(f)
          ? [
              {
                validator: async (_: unknown, v: string) => {
                  if (v)
                    try {
                      JSON.parse(v)
                    } catch {
                      throw Error(t.invalidJson)
                    }
                },
              },
            ]
          : []),
      ]}
    >
      {input}
    </Form.Item>
  )
}

function JobFields({ action }: { action: Action }) {
  const { t, required } = useLocale()
  const { call } = useConsole()
  const { data, error } = useQuery(async () => {
    async function choices(action: 'ListPipeline' | 'ListTranscodeTemplate', list: string, id: string) {
      const result: { label: string; value: string }[] = []
      for (let page = 1; ; page++) {
        const response: Row = await call(action, { PageSize: 100, PageNo: page })
        const rows: Row[] = response[list] || []
        result.push(...rows.map((row) => ({ label: row.Name, value: row[id] })))
        if (rows.length === 0 || result.length >= response.Total) return result
      }
    }
    const empty: { label: string; value: string }[] = []
    const [b, pipes, templates] = await Promise.all([
      call('ListBuckets'),
      action === 'SubmitMediaWorkflowJob' ? empty : choices('ListPipeline', 'PipelineList', 'PipelineId'),
      action === 'SubmitJobs'
        ? choices('ListTranscodeTemplate', 'TranscodeTemplateList', 'TranscodeTemplateId')
        : empty,
    ])
    return {
      pipes,
      templates,
      buckets: (b.BucketList || [])
        .filter((b) => b.Status === 'Active')
        .map(({ Bucket }) => ({ value: Bucket, label: Bucket })),
    }
  })
  return (
    <>
      {error && <Alert type="error" title={error} />}
      {data && !data.buckets.length && <Alert type="warning" title={t.needBucket} />}
      <Form.Item label={t.inputBucket} name={['Input', 'Bucket']} rules={required}>
        <Select showSearch options={data?.buckets} placeholder={t.selectBucket} />
      </Form.Item>
      <Form.Item label={t.inputPath} name={['Input', 'Object']} rules={required}>
        <Input placeholder="video/source.mp4" />
      </Form.Item>
      {action !== 'SubmitMediaWorkflowJob' && (
        <Form.Item label={t.pipeline} name="PipelineId">
          <Select
            allowClear
            showSearch={{ optionFilterProp: 'label' }}
            options={data?.pipes}
            placeholder={t.defaultPipeline}
          />
        </Form.Item>
      )}
      {['SubmitJobs', 'SubmitSnapshotJob'].includes(action) && (
        <Form.Item label={t.outputBucket} name="OutputBucket">
          <Select allowClear placeholder={t.sameBucket} options={data?.buckets} />
        </Form.Item>
      )}
      {action === 'SubmitJobs' && (
        <>
          {data && !data.templates.length && <Alert type="warning" title={t.needTemplate} />}
          <Form.List name="Outputs">
            {(items, { add, remove }) => (
              <>
                {items.map(({ key, name }) => (
                  <div className="output" key={key}>
                    <Form.Item label={t.transcodeTemplate} name={[name, 'TemplateId']} rules={required}>
                      <Select
                        showSearch={{ optionFilterProp: 'label' }}
                        options={data?.templates}
                        placeholder={t.selectTemplate}
                      />
                    </Form.Item>
                    <Form.Item label={t.outputPath} name={[name, 'OutputObject']} rules={required}>
                      <Input placeholder="output/video.mp4" />
                    </Form.Item>
                    {items.length > 1 && (
                      <Button
                        aria-label={t.removeOutput}
                        type="text"
                        icon={<MinusCircleOutlined />}
                        onClick={() => remove(name)}
                      />
                    )}
                  </div>
                ))}
                <Button
                  type="dashed"
                  block
                  icon={<PlusOutlined />}
                  disabled={items.length >= 20}
                  onClick={() => add()}
                >
                  {t.addOutput}
                </Button>
              </>
            )}
          </Form.List>
        </>
      )}
    </>
  )
}

export function VodChoice({ field }: { field: Field }) {
  const { t, required } = useLocale()
  const { call } = useConsole()
  const groups = field.name === 'TemplateGroupId'
  const { data, error, loading } = useQuery(async () => {
    if (groups)
      return (
        (await call('ListTranscodeTemplateGroups', { PageSize: 100 })).TranscodeTemplateGroupList?.map(
          (g) => ({
            value: Number(g.TranscodeTemplateGroupId),
            label: g.Name + (g.IsDefault ? ' · ' + t.default : ''),
          }),
        ) || []
      )
    const list = (await call('GetCategories')).CategoryList || []
    const opts = [{ value: 0, label: field.name === 'ParentId' ? t.rootCategory : t.uncategorized }]
    function walk(nodes: Row[], prefix = '') {
      for (const c of nodes) {
        if (field.name === 'ParentId' && c.Level >= 3) continue
        opts.push({ value: c.CategoryId, label: prefix + c.CategoryName })
        walk(c.SubCategories || [], prefix + c.CategoryName + ' / ')
      }
    }
    walk(list)
    return opts
  }, field.name)
  return (
    <Form.Item
      name={field.name}
      label={t[titles[field.name]]}
      rules={field.required ? required : []}
      help={error}
      validateStatus={error ? 'error' : undefined}
    >
      <Select
        loading={loading}
        options={data}
        allowClear={!field.required}
        placeholder={groups ? (field.required ? t.selectGroup : t.sourceOnly) : t.selectCategory}
      />
    </Form.Item>
  )
}

function EditorForm({ action, row, close }: { action: Action; row?: Row; close: () => void }) {
  const { t, required } = useLocale()
  const { call, refresh, inspect } = useConsole()
  const { message } = App.useApp()
  const [loading, busy] = useState(false)
  const [error, fail] = useState('')
  const [form] = Form.useForm()
  const callback = Form.useWatch('Callback', form)
  const isJob = !isVod && action.startsWith('Submit')
  const submit = async (values: Row) => {
    busy(true)
    fail('')
    try {
      const out: Row = await call(action, parse(t, action, values))
      close()
      refresh()
      if (out.UploadJobIds) inspect(t.pullSubmitted, out)
      else if (out.AccessKey) inspect(t.keyCreated, out)
      else message.success(isJob ? t.jobSubmitted : t.saved)
    } catch (e) {
      fail((e as Error).message)
    } finally {
      busy(false)
    }
  }
  return (
    <Form
      layout="vertical"
      form={form}
      initialValues={initial(action, row)}
      onFinish={submit}
      autoComplete="off"
    >
      {isJob && <JobFields action={action} />}
      {fields(action).map((f) => {
        const k = f.name
        if (isVod && vodFields.includes(k)) return <VodField key={k} name={k} />
        if (
          isVod &&
          ((k === 'CategoryId' && !action.includes('Category')) ||
            k === 'ParentId' ||
            k === 'TemplateGroupId')
        )
          return <VodChoice key={k} field={f} />
        if (
          row &&
          (isVod
            ? [
                'VideoId',
                'FileId',
                'ImageId',
                'CategoryId',
                'DomainName',
                'TranscodeTemplateGroupId',
                'WatermarkId',
              ].includes(k) && !(action === 'UpdateAttachedFileInfo' && k === 'VideoId')
            : k.endsWith('Id') || k === 'Bucket') &&
          k in row
        )
          return (
            <Form.Item key={k} name={k} hidden>
              <Input />
            </Form.Item>
          )
        if (isJob && ['Input', 'Outputs', 'PipelineId', 'OutputBucket', 'OutputLocation'].includes(k))
          return null
        if (action.endsWith('SnapshotTemplate') && !['Name', 'SnapshotConfig'].includes(k)) return null
        if (k === 'NotifyConfig')
          return (
            <div key={k}>
              <Form.Item name="Callback" label={t.callback}>
                <Select
                  options={[
                    ...(row ? [{ label: t.keepConfig, value: 'keep' }] : []),
                    { label: t.off, value: 'None' },
                    { label: t.setWebhook, value: 'Webhook' },
                  ]}
                />
              </Form.Item>
              {callback === 'Webhook' && (
                <>
                  <Form.Item
                    name="URL"
                    label={t.callbackUrl}
                    rules={required}
                    initialValue={row?.NotifyConfig?.URL}
                  >
                    <Input placeholder="https://" />
                  </Form.Item>
                  <Form.Item name="Secret" label={t.webhookKey} extra={t.replaceKey}>
                    <Input.Password autoComplete="new-password" />
                  </Form.Item>
                  <Form.Item name="Events" label={t.eventNames} initialValue={row?.NotifyConfig?.Events}>
                    <Select mode="tags" placeholder={t.receiveAll} />
                  </Form.Item>
                </>
              )}
            </div>
          )
        if (action === 'UpdateUser' && k === 'Status') return null
        return <Parameter key={k} f={f} />
      })}
      {error && <Alert type="error" showIcon title={error} />}
      <div className="submit">
        <Space>
          <Button onClick={close}>{t.cancel}</Button>
          <Button type="primary" htmlType="submit" loading={loading}>
            {isJob ? t.submit : t.save}
          </Button>
        </Space>
      </div>
    </Form>
  )
}

export function Editor({ edit, close }: { edit: Edit; close: () => void }) {
  const { t } = useLocale()
  const [action, select] = useState(edit.action)
  return (
    <Drawer title={edit.title} size={540} open onClose={close}>
      {edit.action === 'SubmitJobs' && (
        <Tabs
          items={Object.entries(jobs).map(([key, label]) => ({ key, label: t[label] }))}
          activeKey={action}
          onChange={(v) => select(v as Action)}
        />
      )}
      <EditorForm key={action} action={action} row={edit.row} close={close} />
    </Drawer>
  )
}

function Tester({ action }: { action: Action }) {
  const { t } = useLocale()
  const { call, refresh } = useConsole()
  const { modal } = App.useApp()
  const [result, setResult] = useState('')
  const [params, setParams] = useState('{}')
  const [loading, busy] = useState(false)
  const [tab, setTab] = useState('ts')
  const method = action[0].toLowerCase() + action.slice(1)
  const clientName = isVod ? 'VodClient' : 'MpsClient'
  const examples: Record<string, string> = {
    ts: `import { ${clientName} } from '@openvaas/sdk'\n\nconst client = new ${clientName}()\nconst result = await client.${method}(${params})\nconsole.log(result.RequestId)`,
    py: `import json\nfrom openvaas import ${clientName}\n\nclient = ${clientName}()\nparams = json.loads(${JSON.stringify(params)})\nresult = client.call("${action}", params)\nprint(result.get("RequestId"))`,
  }
  const run = async (v: Row) => {
    busy(true)
    try {
      const result = await call(action, parse(t, action, v, true))
      setResult(pretty(result))
      if (!/^(List|Query|Search|Get|Describe)/.test(action)) refresh()
    } catch (e) {
      setResult((e as Error).message)
    } finally {
      busy(false)
    }
  }
  return (
    <div className="tester">
      <Form
        layout="vertical"
        className="panel"
        onFinish={(values) => {
          if (/^(Delete|Cancel|Disable|Deactivate)/.test(action)) {
            modal.confirm({
              title: t.confirmAction(action),
              okButtonProps: { danger: true },
              onOk: () => run(values),
            })
          } else run(values)
        }}
        autoComplete="off"
        onValuesChange={(_, v) => {
          try {
            setParams(
              JSON.stringify(
                parse(t, action, v, true),
                (key, val) =>
                  secret.test(key) ||
                  /functions|url|userdata|originaddress|notifyconfig|objectpath/i.test(key)
                    ? '***'
                    : val,
                2,
              ),
            )
          } catch {
            setParams('{}')
          }
        }}
      >
        <h2>{action}</h2>
        <p>{definitions.find((d) => d.name === action)?.doc}</p>
        {fields(action).map((f) => (
          <Parameter key={f.name} f={f} explorer />
        ))}
        {!/^(Query|List|Search|Get|Describe)/.test(action) && <Alert type="warning" title={t.writeWarning} />}
        <Button loading={loading} type="primary" htmlType="submit" icon={<SendOutlined />}>
          {t.send}
        </Button>
      </Form>
      <div>
        <section className="panel">
          <h2>{t.response}</h2>
          <pre>{result || t.waiting}</pre>
        </section>
        <section className="panel">
          <h2>{t.examples}</h2>
          <p>{t.sdkHelp(service)}</p>
          <Tabs
            activeKey={tab}
            items={[
              { key: 'ts', label: 'TypeScript' },
              { key: 'py', label: 'Python' },
            ]}
            onChange={setTab}
          />
          <Typography.Text copyable={{ text: examples[tab] }}>{t.copyCode}</Typography.Text>
          <pre>{examples[tab]}</pre>
        </section>
      </div>
    </div>
  )
}

export function Explorer() {
  const { t, options } = useLocale()
  const { writable, session } = useConsole()
  const [action, select] = useState<Action>(isVod ? 'ListVideos' : 'ListJobs')
  return (
    <>
      <div className="title">
        <h1>{t.explorer}</h1>
        <Select
          showSearch
          value={action}
          onChange={select}
          style={{ width: 285, maxWidth: '100%' }}
          options={options(
            actions
              .filter(
                (a) =>
                  (a.name !== 'DescribeOperationLogs' || session.Audit) &&
                  (a.name !== 'DescribeVodPlayerAccessKey' || writable),
              )
              .filter(
                (a) => a.auth === 'user' && (writable || /^(Query|List|Search|Get|Describe)/.test(a.name)),
              )
              .map((a) => a.name),
          )}
        />
      </div>
      <Tester key={action} action={action} />
    </>
  )
}
