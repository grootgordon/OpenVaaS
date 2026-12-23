import { useLocale } from './i18n'
import { Button, Checkbox, Form, Input, Select, Space } from 'antd'
import { MinusCircleOutlined, PlusOutlined } from '@ant-design/icons'
import { useConsole, useQuery, type Row } from './api'

const events = [
  'UploadComplete',
  'TranscodeComplete',
  'SnapshotComplete',
  'ImageUploadComplete',
  'FileUploadComplete',
  'URLUploadComplete',
]

function Watermarks() {
  const { t } = useLocale()
  const { call } = useConsole()
  const { data, loading, error } = useQuery(() => call('ListWatermark', { PageSize: 100 }))
  return (
    <Form.Item
      name="WatermarkData"
      label={t.applyWatermark}
      help={error}
      getValueProps={(value?: Row[]) => ({ value: value?.map((r) => r.WatermarkId) })}
      getValueFromEvent={(ids: string[]) => ids.map((WatermarkId) => ({ WatermarkId }))}
    >
      <Select
        mode="multiple"
        loading={loading}
        allowClear
        placeholder={t.selectWatermark}
        options={data?.WatermarkList?.map((w) => ({ value: w.WatermarkId, label: w.Name }))}
      />
    </Form.Item>
  )
}

function Sources() {
  const { t } = useLocale()
  return (
    <Form.List name="UploadURLs">
      {(items, { add, remove }) => (
        <>
          {items.map(({ key, name }, i) => (
            <section key={key}>
              <div className="panel-head">
                <b>{t.sourceVideo(i + 1)}</b>
                {items.length > 1 && (
                  <Button
                    type="text"
                    danger
                    aria-label={t.removeSource}
                    icon={<MinusCircleOutlined />}
                    onClick={() => remove(name)}
                  />
                )}
              </div>
              <Form.Item
                name={[name, 'SourceURL']}
                label={t.videoUrl}
                rules={[{ required: true, type: 'url', message: t.invalidUrl }]}
              >
                <Input placeholder="https://example.org/video.mp4" autoComplete="off" />
              </Form.Item>
              <Space.Compact block>
                <Form.Item name={[name, 'Title']} style={{ width: '50%' }}>
                  <Input placeholder={t.optionalTitle} />
                </Form.Item>
                <Form.Item name={[name, 'FileName']} style={{ width: '50%' }}>
                  <Input placeholder={t.fileWithExtension} />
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
              {t.addSource}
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
  const { t, label } = useLocale()
  switch (name) {
    case 'UploadURLs':
      return <Sources />
    case 'EventTypes':
      return (
        <Form.Item name={name} label={t.events}>
          <Select
            options={events.map((value) => ({ value, label: label(value) + ' · ' + value }))}
            mode="multiple"
            placeholder={t.subscribeAll}
            allowClear
          />
        </Form.Item>
      )
    case 'CallbackURL':
      return (
        <Form.Item
          name={name}
          label={t.callbackUrl}
          rules={[{ required: true, type: 'url', message: t.invalidUrl }]}
        >
          <Input placeholder="https://example.org/webhooks/vod" autoComplete="off" />
        </Form.Item>
      )
    case 'AuthKey':
      return (
        <Form.Item name={name} label={t.callbackKey} extra={t.keepKey}>
          <Input.Password autoComplete="new-password" />
        </Form.Item>
      )
    case 'DomainNames':
      return (
        <Form.Item name={name} label={t.playbackDomain} rules={[{ required: true, message: t.selectDomain }]}>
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
          <Checkbox>{t.encryptHls}</Checkbox>
        </Form.Item>
      )
  }
  return null
}
