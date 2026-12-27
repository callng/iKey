import { parse } from 'yaml'

type Ref = { $ref: string }
type Schema = {
  title?: string
  description?: string
  type?: string
  format?: string
  example?: unknown
  nullable?: boolean
  properties?: Record<string, Schema | Ref>
  required?: string[]
  allOf?: (Schema | Ref)[]
  oneOf?: (Schema | Ref)[]
}
type Parameter = {
  in: 'path' | 'query' | 'header'
  name: string
  required?: boolean
  description?: string
  schema: Schema | Ref
}
type JsonContent = { content: { 'application/json': { schema: Schema | Ref } } }
type ApiResponse = JsonContent & { description: string }
type Operation = {
  operationId: string
  tags: string[]
  'x-group': string
  summary: string
  description: string
  parameters?: (Parameter | Ref)[]
  security?: { Bearer?: string[] }[]
  requestBody?: JsonContent
  responses: Record<string, ApiResponse | Ref>
}
type Specification = {
  paths: Record<string, Record<string, Operation>>
  components: {
    schemas: Record<string, Schema>
    parameters: Record<string, Parameter>
    responses: Record<string, ApiResponse>
  }
}

export type Field = {
  name: string
  source: Parameter['in'] | 'body' | 'response'
  type: string
  required: boolean
  description: string
  example: unknown
  secret: boolean
  children: Field[]
}
export type Endpoint = {
  id: string
  group: string
  summary: string
  description: string
  method: string
  path: string
  params: Field[]
  bodies: { title?: string; fields: Field[] }[]
  result: Field[]
  errors: { status: string; description: string }[]
}

function resolve<T extends object>(item: T | Ref, definitions: Record<string, T>): T {
  if (!('$ref' in item)) return item
  const definition = definitions[item.$ref.slice(item.$ref.lastIndexOf('/') + 1)]
  if (!definition) throw new Error('找不到接口定义 ' + item.$ref)
  return definition
}

export function exampleObject(fields: Field[]) {
  return Object.fromEntries(fields.map((field) => [field.name, field.example]))
}

export function clientEndpoints(yaml: string): Endpoint[] {
  const { paths, components }: Specification = parse(yaml)

  // Merge inherited fields and their required flags together, including login's session fields.
  function schema(item: Schema | Ref): Schema {
    const { allOf, ...own } = resolve(item, components.schemas)
    if (!allOf) return own
    const parts = [...allOf.map(schema), own]
    return {
      ...Object.assign({}, ...parts),
      properties: Object.assign({}, ...parts.map((part) => part.properties)),
      required: parts.flatMap((part) => part.required ?? []),
    }
  }

  function fields(parent: Schema, source: 'body' | 'response'): Field[] {
    return Object.entries(parent.properties ?? {}).map(([name, item]) => {
      const value = schema(item)
      const children = fields(value, source)
      const type = value.format === 'date-time' ? 'date-time' : value.type
      return {
        name,
        source,
        type: (type || 'object') + (value.nullable ? ' | null' : ''),
        required: parent.required?.includes(name) ?? false,
        description: value.description ?? '',
        example: value.example ?? exampleObject(children),
        secret: value.format === 'password',
        children,
      }
    })
  }

  function parameter(item: Parameter | Ref): Field {
    const param = resolve(item, components.parameters)
    const value = schema(param.schema)
    return {
      name: param.name,
      source: param.in,
      type: value.type ?? 'string',
      required: !!param.required,
      description: param.description ?? value.description ?? '',
      example: value.example,
      secret: value.format === 'password',
      children: [],
    }
  }

  const endpoints: Endpoint[] = []
  for (const [path, methods] of Object.entries(paths)) {
    if (!path.startsWith('/api/client/v1/')) continue
    for (const [method, op] of Object.entries(methods)) {
      if (!op.tags?.includes('client')) continue
      const params = (op.parameters ?? []).map(parameter)
      if (op.security?.some((rule) => rule.Bearer)) {
        params.unshift(
          parameter({
            name: 'Authorization',
            in: 'header',
            required: true,
            description: '填写 Bearer 和登录返回的 token，中间留一个空格。',
            schema: { type: 'string', format: 'password', example: '<会话令牌>' },
          })
        )
      }
      const body = op.requestBody && schema(op.requestBody.content['application/json'].schema)
      const variants = body?.oneOf?.map(schema) ?? (body ? [body] : [])
      const success = resolve(op.responses['200'], components.responses)
      endpoints.push({
        id: op.operationId,
        group: op['x-group'],
        summary: op.summary,
        description: op.description,
        path,
        method: method.toUpperCase(),
        params,
        bodies: variants.map((variant) => ({ title: variant.title, fields: fields(variant, 'body') })),
        result: fields(schema(success.content['application/json'].schema), 'response'),
        errors: Object.entries(op.responses)
          .filter(([status]) => status !== '200')
          .map(([status, response]) => ({
            status,
            description: resolve(response, components.responses).description,
          })),
      })
    }
  }
  return endpoints
}

export function requestPath(endpoint: Endpoint, values: Record<string, string>) {
  let path = endpoint.path
  const query = new URLSearchParams()
  for (const { name, source } of endpoint.params) {
    const value = values[name]?.trim()
    if (!value) continue
    if (source === 'path') path = path.replace('{' + name + '}', encodeURIComponent(value))
    if (source === 'query') query.set(name, value)
  }
  return query.size ? path + '?' + query : path
}

export function requestHeaders(endpoint: Endpoint, values: Record<string, string>) {
  const headers: Record<string, string> = {}
  if (endpoint.bodies.length) headers['Content-Type'] = 'application/json'
  for (const { source, name } of endpoint.params) {
    if (source !== 'header') continue
    const value = values[name].trim()
    headers[name] = name === 'Authorization' ? 'Bearer ' + value.replace(/^Bearer\s+/i, '') : value
  }
  return headers
}

export function curlExample(endpoint: Endpoint, variant: number, appID: string) {
  const sample = Object.fromEntries(endpoint.params.map((param) => [param.name, String(param.example)]))
  const validApp = /^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$/.test(appID)
  if (validApp && 'app_id' in sample) sample.app_id = appID
  const url = location.origin + requestPath(endpoint, sample)
  const args = [`curl -X ${endpoint.method} '${url}'`]
  for (const [name, value] of Object.entries(requestHeaders(endpoint, sample))) {
    args.push(`-H '${name}: ${value}'`)
  }
  const body = endpoint.bodies[variant]
  if (body) {
    const payload = exampleObject(body.fields)
    if (validApp && 'app_id' in payload) payload.app_id = appID
    args.push(`-d '${JSON.stringify(payload, null, 2)}'`)
  }
  return args.join(' ')
}
