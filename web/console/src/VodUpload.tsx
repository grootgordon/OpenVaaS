import { useEffect, useRef, useState } from 'react'
import { Alert, App, Button, Checkbox, Drawer, Form, Input, Progress, Space, Upload } from 'antd'
import { CloudUploadOutlined } from '@ant-design/icons'
import { useConsole, type Row } from './api'
import { VodChoice } from './Forms'

export type UploadKind = 'video' | 'image' | 'attached'
const names = { video: '视频', image: '图片', attached: '辅助文件' }
const extensions = {
  video: 'video/*,.mkv,.flv,.ts',
  image: '.png,.jpg,.jpeg,.webp,.gif,.bmp',
  attached: '.vtt,.ass,.ssa,.srt,.ttml,.lrc,.dfxp,.txt,.json,.xml,.pdf,.zip',
}

const chunkSize = 16 * 1024 * 1024

type Part = { PartNumber: number; Size: number; SHA256: string }

// Compute one chunk at a time. On insecure origins Web Crypto may be
// unavailable. Re-uploading the chunk is safe in that case.
async function canReuse(blob: Blob, part?: Part) {
  if (!part || part.Size !== blob.size || !part.SHA256 || !globalThis.crypto?.subtle) return false
  const digest = await crypto.subtle.digest('SHA-256', await blob.arrayBuffer())
  const hex = Array.from(new Uint8Array(digest), (byte) => byte.toString(16).padStart(2, '0')).join('')
  return hex === part.SHA256
}

// The browser uses the same-origin upload gateway. A ticket never goes in
// the address bar, browser storage or a form sent to another origin.
async function transfer(ticket: Row, file: File, signal: AbortSignal, progress: (value: number) => void) {
  if (ticket.FileSize && Number(ticket.FileSize) !== file.size) {
    throw new Error('文件大小与原记录不一致，请选择最初上传的文件')
  }
  const auth = JSON.parse(atob(ticket.UploadAuth))
  const target = '/upload/' + auth.Kind + '/' + encodeURIComponent(auth.Id)
  function send(path: string, body: Blob | null, start: number) {
    return new Promise<void>((resolve, reject) => {
      if (signal.aborted) return reject(new Error('上传已取消'))
      const xhr = new XMLHttpRequest()
      const cancel = () => xhr.abort()
      signal.addEventListener('abort', cancel, { once: true })
      xhr.onloadend = () => signal.removeEventListener('abort', cancel)
      xhr.open(body ? 'PUT' : 'POST', target + path)
      xhr.setRequestHeader('X-Upload-Token', auth.UploadToken)
      xhr.responseType = 'json'
      xhr.upload.onprogress = (e) =>
        progress(Math.min(99, Math.floor(((start + e.loaded) * 100) / file.size)))
      xhr.onerror = () => reject(new Error('网络连接中断，请重试'))
      xhr.onabort = () => reject(new Error('上传已取消'))
      xhr.onload = () =>
        xhr.status === 200 && xhr.response
          ? resolve()
          : reject(new Error(xhr.response?.Message || '上传失败，HTTP ' + xhr.status))
      xhr.send(body)
    })
  }
  const parts = Math.ceil(file.size / chunkSize)
  if (parts === 1) await send('', file, 0)
  else {
    const uploaded = new Map<number, Part>()
    for (const part of ticket.UploadedParts || []) uploaded.set(part.PartNumber, part)
    for (let i = 0; i < parts; i++) {
      if (signal.aborted) throw new Error('上传已取消')
      const start = i * chunkSize
      const chunk = file.slice(start, start + chunkSize)
      if (await canReuse(chunk, uploaded.get(i + 1))) {
        progress(Math.min(99, Math.floor(((start + chunk.size) * 100) / file.size)))
        continue
      }
      await send('?part=' + (i + 1) + '&parts=' + parts, chunk, start)
    }
    await send('/complete?parts=' + parts, null, file.size)
  }
}

export function VodUpload({
  kind,
  videoId,
  close,
}: {
  kind: UploadKind
  videoId?: string
  close: () => void
}) {
  const { call, refresh } = useConsole()
  const { message } = App.useApp()
  const [file, choose] = useState<File>()
  const [loading, busy] = useState(false)
  const [error, fail] = useState('')
  const [percent, progress] = useState(0)
  const [form] = Form.useForm()
  const pending = useRef<string | undefined>(videoId)
  const controller = useRef<AbortController | null>(null)
  useEffect(() => () => controller.current?.abort(), [])
  const submit = async (values: Row) => {
    if (!file?.size) return fail('请选择非空文件')
    busy(true)
    fail('')
    progress(0)
    const task = new AbortController()
    controller.current = task
    try {
      const { cover, ...metadata } = values
      const params = { ...metadata, FileName: file.name, FileSize: file.size }
      const ticket: Row =
        kind === 'video'
          ? pending.current
            ? await call('RefreshUploadVideo', { VideoId: pending.current })
            : await call('CreateUploadVideo', params)
          : kind === 'image'
            ? await call('CreateUploadImage', params)
            : await call('CreateUploadAttachedFile', params)
      pending.current = ticket.VideoId
      await transfer(ticket, file, task.signal, progress)
      if (task.signal.aborted) return
      progress(100)
      if (kind === 'video' && cover) {
        try {
          await call('SubmitSnapshotJob', { VideoId: ticket.VideoId, Count: 1, CoverSnapshot: true })
        } catch (e) {
          message.warning('视频已上传，生成封面失败。' + (e as Error).message)
        }
      }
      message.success(names[kind] + '上传完成')
      refresh()
      close()
    } catch (e) {
      if (!task.signal.aborted) fail((e as Error).message)
      if (task.signal.aborted) fail('上传已取消，可重新上传')
      refresh()
    } finally {
      busy(false)
    }
  }
  return (
    <Drawer
      open
      title={(videoId ? '继续上传' : '上传') + names[kind]}
      onClose={close}
      size={520}
      closable={!loading}
      mask={{ closable: !loading }}
      keyboard={!loading}
    >
      <Form
        form={form}
        layout="vertical"
        onFinish={submit}
        initialValues={{ cover: true }}
        autoComplete="off"
      >
        <Form.Item>
          <Upload.Dragger
            accept={extensions[kind]}
            showUploadList={false}
            disabled={loading}
            maxCount={1}
            beforeUpload={(f) => {
              choose(f)
              fail('')
              progress(0)
              if (!videoId) {
                pending.current = undefined
                form.setFieldValue('Title', f.name.replace(/\.[^.]+$/, ''))
              }
              return false
            }}
          >
            <div className="vod-drop">
              <CloudUploadOutlined />
              <strong>{file ? file.name : '拖放文件到这里，或点击选择文件'}</strong>
              <p>
                {file
                  ? (file.size / 1048576).toFixed(2) + ' MiB'
                  : videoId
                    ? '选择原始文件，自动跳过已校验的分片'
                    : '大于 16 MiB 的文件自动分片上传'}
              </p>
            </div>
          </Upload.Dragger>
        </Form.Item>
        {!pending.current && (
          <fieldset disabled={loading} className="vod-form">
            <Form.Item name="Title" label="标题">
              <Input maxLength={128} placeholder="默认使用文件名" />
            </Form.Item>
            {kind !== 'attached' ? (
              <>
                <VodChoice field={{ name: 'CategoryId', type: { kind: 'int' } }} />
                <Form.Item name="Tags" label="标签">
                  <Input placeholder="多个标签请用逗号分隔" />
                </Form.Item>
              </>
            ) : (
              <Form.Item name="VideoId" label="关联视频 ID">
                <Input placeholder="可选" />
              </Form.Item>
            )}
            {kind === 'video' && <VodChoice field={{ name: 'TemplateGroupId', type: { kind: 'int' } }} />}
          </fieldset>
        )}
        {kind === 'video' && (
          <Form.Item name="cover" valuePropName="checked">
            <Checkbox disabled={loading}>上传后截取首帧作为封面</Checkbox>
          </Form.Item>
        )}
        {loading && (
          <>
            <Progress percent={percent} />
            <p>{percent >= 99 ? '正在完成上传并提交处理任务…' : '正在传输文件…'}</p>
          </>
        )}
        {error && <Alert showIcon type="error" title={error} />}
        <div className="submit">
          <Space>
            <Button onClick={() => (loading ? controller.current?.abort() : close())}>
              {loading ? '取消上传' : '取消'}
            </Button>
            <Button type="primary" htmlType="submit" loading={loading} disabled={!file}>
              {pending.current ? '继续上传' : '开始上传'}
            </Button>
          </Space>
        </div>
      </Form>
    </Drawer>
  )
}
