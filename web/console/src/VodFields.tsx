import { Button, Checkbox, Form, Input, Select, Space } from 'antd'
import { MinusCircleOutlined, PlusOutlined } from '@ant-design/icons'
import { useConsole, useQuery, type Row } from './api'

const events = [
  ['UploadComplete', '视频上传完成'],
  ['TranscodeComplete', '转码完成'],
  ['SnapshotComplete', '截图完成'],
  ['ImageUploadComplete', '图片上传完成'],
  ['FileUploadComplete', '辅助文件上传完成'],
  ['URLUploadComplete', 'URL 拉取完成'],
].map(([value, label]) => ({ value, label: label + ' · ' + value }))

function Watermarks() {
  const { call } = useConsole()
  const { data, loading, error } = useQuery(() => call('ListWatermark', { PageSize: 100 }))
  return (
    <Form.Item
      name="WatermarkData"
      label="叠加水印"
      help={error}
      getValueProps={(value?: Row[]) => ({ value: value?.map((r) => r.WatermarkId) })}
      getValueFromEvent={(ids: string[]) => ids.map((WatermarkId) => ({ WatermarkId }))}
    >
      <Select
        mode="multiple"
        loading={loading}
        allowClear
        placeholder="选择已有水印，默认使用模板配置"
        options={data?.WatermarkList?.map((w) => ({ value: w.WatermarkId, label: w.Name }))}
      />
    </Form.Item>
  )
}

function Sources() {
  return (
    <Form.List name="UploadURLs">
      {(items, { add, remove }) => (
        <>
          {items.map(({ key, name }, i) => (
            <section key={key}>
              <div className="panel-head">
                <b>来源视频 {i + 1}</b>
                {items.length > 1 && (
                  <Button
                    type="text"
                    danger
                    aria-label="移除来源"
                    icon={<MinusCircleOutlined />}
                    onClick={() => remove(name)}
                  />
                )}
              </div>
              <Form.Item
                name={[name, 'SourceURL']}
                label="视频 URL"
                rules={[{ required: true, type: 'url', message: '请填写完整的 HTTP 或 HTTPS 地址' }]}
              >
                <Input placeholder="https://example.org/video.mp4" autoComplete="off" />
              </Form.Item>
              <Space.Compact block>
                <Form.Item name={[name, 'Title']} style={{ width: '50%' }}>
                  <Input placeholder="标题（可选）" />
                </Form.Item>
                <Form.Item name={[name, 'FileName']} style={{ width: '50%' }}>
                  <Input placeholder="文件名（含扩展名）" />
                </Form.Item>
              </Space.Compact>
            </section>
          ))}
          {items.length < 20 && (
            <Button
              block
              type="dashed"
              icon={<PlusOutlined />}
              style={{ marginBottom: 22 }}
              onClick={() => add({})}
            >
              添加来源
            </Button>
          )}
        </>
      )}
    </Form.List>
  )
}

export const vodFields = [
  'UploadURLs',
  'EventTypes',
  'AuthKey',
  'CallbackURL',
  'WatermarkData',
  'EncryptConfig',
  'DomainNames',
]

export function VodField({ name }: { name: string }) {
  switch (name) {
    case 'UploadURLs':
      return <Sources />
    case 'EventTypes':
      return (
        <Form.Item name={name} label="订阅事件">
          <Select options={events} mode="multiple" placeholder="默认订阅所有事件" allowClear />
        </Form.Item>
      )
    case 'CallbackURL':
      return (
        <Form.Item
          name={name}
          label="回调地址"
          rules={[{ required: true, type: 'url', message: '请填写完整的 HTTP 或 HTTPS 地址' }]}
        >
          <Input placeholder="https://example.org/webhooks/vod" autoComplete="off" />
        </Form.Item>
      )
    case 'AuthKey':
      return (
        <Form.Item
          name={name}
          label="回调签名密钥"
          extra="留空保留已有密钥。建议设置独立的随机密钥并验证回调签名。"
        >
          <Input.Password autoComplete="new-password" />
        </Form.Item>
      )
    case 'DomainNames':
      return (
        <Form.Item name={name} label="播放域名" rules={[{ required: true, message: '请选择域名' }]}>
          <Select mode="tags" tokenSeparators={[',']} />
        </Form.Item>
      )
    case 'WatermarkData':
      return <Watermarks />
    case 'EncryptConfig':
      return (
        <Form.Item
          name={name}
          getValueProps={(value) => ({ checked: !!value })}
          getValueFromEvent={(e) => (e.target.checked ? { EncryptType: 'HLS' } : undefined)}
        >
          <Checkbox>为所有输出启用 HLS 加密（仅限 HLS 模板）</Checkbox>
        </Form.Item>
      )
  }
  return null
}
