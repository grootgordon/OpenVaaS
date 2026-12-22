import { useState } from 'react'
import { VodField, vodFields } from './VodFields'
import { Alert, App, Button, Drawer, Form, Input, InputNumber, Select, Space, Tabs, Typography } from 'antd'
import { MinusCircleOutlined, PlusOutlined, SendOutlined } from '@ant-design/icons'
import vod from '../../../docs/contract/vod.json'
import mps from '../../../docs/contract/mps.json'
import identity from '../../../docs/contract/identity.json'
import { isVod, service, options, pretty, useConsole, useQuery, type Row, type Action } from './api'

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
const titles: Record<string, string> = {
  Name: '名称',
  Title: '标题',
  FileName: '文件名',
  Description: '描述',
  Tags: '标签（用逗号分隔）',
  CoverURL: '封面地址',
  CategoryId: '分类',
  ParentId: '上级分类',
  CategoryName: '分类名称',
  SortValue: '排序值',
  TemplateGroupId: '转码模板组',
  TranscodeTemplateList: '输出规格',
  IsDefault: '默认模板组',
  VideoId: '视频 ID',
  SnapshotType: '截图类型',
  Count: '截图数量',
  Interval: '间隔（秒）',
  CoverSnapshot: '设为视频封面',
  NormalSnapshotConfig: '普通截图参数',
  SpriteSnapshotConfig: '雪碧图参数',
  WatermarkData: '水印列表',
  EncryptConfig: '加密配置',
  CallbackURL: '回调地址',
  AuthKey: '回调签名密钥',
  EventTypes: '订阅事件',
  DomainName: '播放域名',
  SourceType: '源站类型',
  OriginAddress: '源站地址',
  DomainStatus: '域名状态',
  ObjectPath: '完整 URL 或对象路径',
  ObjectType: '刷新类型',
  DomainNames: '域名列表',
  Functions: '配置项',
  UploadURLs: '来源视频',
  State: '状态',
  CapabilityClass: '节点类型',
  MaxConcurrency: '并发配额（0 表示不限）',
  Container: '封装格式',
  Video: '视频参数',
  Audio: '音频参数',
  Watermarks: '水印列表',
  TransConfig: '转码配置',
  MuxConfig: '复用配置',
  SnapshotConfig: '截图配置',
  WatermarkConfig: '水印配置',
  Topology: '工作流拓扑',
  Bucket: '存储桶名称',
  Endpoint: 'S3 兼容端点',
  Region: '区域',
  Scope: '权限范围',
  UserName: '用户名',
  NewUserName: '新用户名',
  Role: '账号类型',
  PipelineId: '处理管道',
  OutputBucket: '输出存储桶',
  OutputLocation: '输出区域',
  ClientRequestId: '幂等请求 ID',
  Priority: '优先级（0–9）',
  UserData: '自定义数据',
  AnalysisConfig: '分析配置',
  AccessKey: isVod ? '新播放密钥（16–128 个字符）' : '存储访问密钥 ID',
  SecretKey: '存储访问密钥 Secret',
}
const jobs: Record<string, string> = {
  SubmitJobs: '视频转码',
  SubmitSnapshotJob: '视频截图',
  SubmitMediaInfoJob: '媒体信息提取',
  SubmitAnalysisJob: '媒体分析',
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
const required = [{ required: true, message: '请填写此项' }]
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
function parse(action: string, values: Row, explorer = false) {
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
        throw new Error(f.name + ' 的 JSON 类型错误')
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
  const label = explorer ? k : titles[k] || k
  const input = nested(f) ? (
    <Input.TextArea
      className="code"
      autoSize={{ minRows: 3, maxRows: 16 }}
      placeholder={kind === 'array' ? '[ ]' : '{ }'}
    />
  ) : secret.test(k) ? (
    <Input.Password autoComplete="new-password" />
  ) : !explorer && choices[k] ? (
    <Select options={options(choices[k])} />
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
      extra={
        !explorer && isVod && k === 'CoverURL'
          ? '留空保留当前封面。也可以在视频详情中通过截图更新。'
          : undefined
      }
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
                      throw Error('请填写有效的 JSON')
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
      buckets: options((b.BucketList || []).filter((b) => b.Status === 'Active').map((b) => b.Bucket)),
    }
  })
  return (
    <>
      {error && <Alert type="error" title={error} />}
      {data && !data.buckets.length && <Alert type="warning" title="请先在存储管理中登记或启用存储桶。" />}
      <Form.Item label="输入存储桶" name={['Input', 'Bucket']} rules={required}>
        <Select showSearch options={data?.buckets} placeholder="选择输入存储桶" />
      </Form.Item>
      <Form.Item label="输入文件路径" name={['Input', 'Object']} rules={required}>
        <Input placeholder="video/source.mp4" />
      </Form.Item>
      {action !== 'SubmitMediaWorkflowJob' && (
        <Form.Item label="处理管道" name="PipelineId">
          <Select
            allowClear
            showSearch={{ optionFilterProp: 'label' }}
            options={data?.pipes}
            placeholder="默认管道"
          />
        </Form.Item>
      )}
      {['SubmitJobs', 'SubmitSnapshotJob'].includes(action) && (
        <Form.Item label="输出存储桶" name="OutputBucket">
          <Select allowClear placeholder="与输入存储桶相同" options={data?.buckets} />
        </Form.Item>
      )}
      {action === 'SubmitJobs' && (
        <>
          {data && !data.templates.length && <Alert type="warning" title="请先在模板管理中创建转码模板。" />}
          <Form.List name="Outputs">
            {(items, { add, remove }) => (
              <>
                {items.map(({ key, name }) => (
                  <div className="output" key={key}>
                    <Form.Item label="转码模板" name={[name, 'TemplateId']} rules={required}>
                      <Select
                        showSearch={{ optionFilterProp: 'label' }}
                        options={data?.templates}
                        placeholder="选择模板"
                      />
                    </Form.Item>
                    <Form.Item label="输出文件路径" name={[name, 'OutputObject']} rules={required}>
                      <Input placeholder="output/video.mp4" />
                    </Form.Item>
                    {items.length > 1 && (
                      <Button
                        aria-label="删除输出"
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
                  添加输出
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
  const { call } = useConsole()
  const groups = field.name === 'TemplateGroupId'
  const { data, error, loading } = useQuery(async () => {
    if (groups)
      return (
        (await call('ListTranscodeTemplateGroups', { PageSize: 100 })).TranscodeTemplateGroupList?.map(
          (g) => ({
            value: Number(g.TranscodeTemplateGroupId),
            label: g.Name + (g.IsDefault ? ' · 默认' : ''),
          }),
        ) || []
      )
    const list = (await call('GetCategories')).CategoryList || []
    const opts = [{ value: 0, label: field.name === 'ParentId' ? '根分类' : '未分类' }]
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
      label={titles[field.name]}
      rules={field.required ? required : []}
      help={error}
      validateStatus={error ? 'error' : undefined}
    >
      <Select
        loading={loading}
        options={data}
        allowClear={!field.required}
        placeholder={groups ? (field.required ? '选择模板组' : '仅上传源文件') : '选择分类'}
      />
    </Form.Item>
  )
}

function EditorForm({ action, row, close }: { action: Action; row?: Row; close: () => void }) {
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
      const out: Row = await call(action, parse(action, values))
      close()
      refresh()
      if (out.UploadJobIds) inspect('已提交拉取任务', out)
      else if (out.AccessKey) inspect('密钥已创建，请立即保存 Secret', out)
      else message.success(isJob ? '已提交任务' : '已保存')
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
              <Form.Item name="Callback" label="回调通知">
                <Select
                  options={[
                    ...(row ? [{ label: '保留当前配置', value: 'keep' }] : []),
                    { label: '关闭', value: 'None' },
                    { label: '设置 Webhook', value: 'Webhook' },
                  ]}
                />
              </Form.Item>
              {callback === 'Webhook' && (
                <>
                  <Form.Item
                    name="URL"
                    label="回调地址"
                    rules={required}
                    initialValue={row?.NotifyConfig?.URL}
                  >
                    <Input placeholder="https://" />
                  </Form.Item>
                  <Form.Item
                    name="Secret"
                    label="回调密钥"
                    extra="保存后将替换原有密钥，留空表示不设置密钥。"
                  >
                    <Input.Password autoComplete="new-password" />
                  </Form.Item>
                  <Form.Item name="Events" label="事件名称" initialValue={row?.NotifyConfig?.Events}>
                    <Select mode="tags" placeholder="默认接收全部事件" />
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
          <Button onClick={close}>取消</Button>
          <Button type="primary" htmlType="submit" loading={loading}>
            {isJob ? '提交' : '保存'}
          </Button>
        </Space>
      </div>
    </Form>
  )
}

export function Editor({ edit, close }: { edit: Edit; close: () => void }) {
  const [action, select] = useState(edit.action)
  return (
    <Drawer title={edit.title} size={540} open onClose={close}>
      {edit.action === 'SubmitJobs' && (
        <Tabs
          items={Object.entries(jobs).map(([key, label]) => ({ key, label }))}
          activeKey={action}
          onChange={(v) => select(v as Action)}
        />
      )}
      <EditorForm key={action} action={action} row={edit.row} close={close} />
    </Drawer>
  )
}

function Tester({ action }: { action: Action }) {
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
      const result = await call(action, parse(action, v, true))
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
              title: '确认执行 ' + action + '？',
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
                parse(action, v, true),
                (key, val) => (secret.test(key) || /functions|url|userdata|originaddress|notifyconfig|objectpath/i.test(key) ? '***' : val),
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
        {!/^(Query|List|Search|Get|Describe)/.test(action) && (
          <Alert type="warning" title="此操作会修改实际资源，请确认请求参数。" />
        )}
        <Button loading={loading} type="primary" htmlType="submit" icon={<SendOutlined />}>
          发送请求
        </Button>
      </Form>
      <div>
        <section className="panel">
          <h2>响应结果</h2>
          <pre>{result || '等待发送请求'}</pre>
        </section>
        <section className="panel">
          <h2>SDK 示例</h2>
          <p>使用环境变量配置 {service} 端点和访问密钥。</p>
          <Tabs
            activeKey={tab}
            items={[
              { key: 'ts', label: 'TypeScript' },
              { key: 'py', label: 'Python' },
            ]}
            onChange={setTab}
          />
          <Typography.Text copyable={{ text: examples[tab] }}>复制代码</Typography.Text>
          <pre>{examples[tab]}</pre>
        </section>
      </div>
    </div>
  )
}

export function Explorer() {
  const { writable, session } = useConsole()
  const [action, select] = useState<Action>(isVod ? 'ListVideos' : 'ListJobs')
  return (
    <>
      <div className="title">
        <h1>接口调试台</h1>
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
