import React, { useContext, useState } from 'react';
import { reactJsonTheme } from '../registry/helper';
import dynamic from 'next/dynamic';
import { SectionBody, ArrayFormatter, SectionHeading } from '../data-formatter';
import _ from 'lodash';
import {
  BBChart,
  Box,
  ChevronRightIcon,
  CodeFormatter,
  ContainerFormatter,
  ExpandMoreIcon,
  extractPodVolumnTables,
  Grid2,
  KeyValueInRow,
  LabelFormatter,
  ListFormatter,
  NumberStateFormatter,
  OperatorDynamicFormatter,
  SecretFormatter,
  splitCamelCaseString,
  StatusFormatter,
  styled,
  TableDataFormatter,
  TextWithLinkFormatter,
  Typography,
} from '@sistent/sistent';
import type { MemoryUsage } from '@sistent/sistent';
import { useTheme } from '@/theme';

type FormatterMap = Record<string, (value: any) => React.ReactNode>;
type ResourceFormatterProps = {
  data: any;
};

const ReactJson = dynamic(() => import('@microlink/react-json-view'), { ssr: false });
const FormatterContext = React.createContext<{ propertyFormatters: FormatterMap }>({
  propertyFormatters: {},
});
const LevelContext = React.createContext(0);

export const ColourContainer = styled('div')(({ theme }) => ({
  backgroundColor: theme.palette.background.card,
  padding: '1rem',
  [theme.breakpoints.down(599)]: {
    width: '60vw',
  },
  width: '100%',
  overflow: 'scroll',
}));

export const JSONViewFormatter = ({ data }: ResourceFormatterProps) => {
  const theme = useTheme();
  const rjvTheme = React.useMemo(() => reactJsonTheme(theme), [theme]);

  return (
    <ReactJson
      theme={rjvTheme}
      name={false}
      iconStyle="circle"
      src={data}
      style={{
        fontSize: 'inherit',
        minHeight: 'inherit',
        padding: '1.1rem',
      }}
      displayObjectSize={false}
      collapsed={3}
      displayDataTypes={false}
    />
  );
};

const Level = ({ children }: { children: React.ReactNode }) => {
  const level = useContext(LevelContext);
  return <LevelContext.Provider value={level + 1}> {children} </LevelContext.Provider>;
};

const ResourceDynamicFormatter = ({ data }: ResourceFormatterProps) => {
  const { propertyFormatters } = useContext(FormatterContext);
  const level = useContext(LevelContext);

  if (_.isString(data)) {
    return <SectionBody body={data}></SectionBody>;
  }

  if (_.isArray(data)) {
    return <ArrayFormatter items={data} style={{}} />;
  }

  if (_.isObject(data)) {
    return Object.entries(data).map(([title, data]) => {
      if (!title.trim() || !data || _.isEmpty(data)) {
        return null;
      }

      if (propertyFormatters?.[title]) {
        return (
          <Grid2 key={title} size={{ sm: 12 }}>
            {propertyFormatters[title](data)}
          </Grid2>
        );
      }

      if (typeof data == 'string') {
        return <KeyValueInRow key={title} Key={title} Value={data} />;
      }

      return (
        <Grid2
          key={title}
          size={{
            sm: 12,
          }}
          style={{
            marginBlock: '0.25rem',
          }}
        >
          <SectionHeading level={level} isLevel>
            {title}
          </SectionHeading>
          <Level>
            <ResourceDynamicFormatter data={data} />
          </Level>
        </Grid2>
      );
    });
  }

  return null;
};

type UsageQuantities = Partial<NonNullable<React.ComponentProps<typeof MemoryUsage>['capacity']>>;

const nodeResources = [
  ['cpu', 'CPU'],
  ['memory', 'Memory'],
  ['ephemeral-storage', 'Ephemeral storage'],
] as const;

const quantityMultipliers: Record<string, number> = {
  '': 1,
  n: 1e-9,
  u: 1e-6,
  m: 1e-3,
  k: 1e3,
  M: 1e6,
  G: 1e9,
  T: 1e12,
  P: 1e15,
  E: 1e18,
  Ki: 1024,
  Mi: 1024 ** 2,
  Gi: 1024 ** 3,
  Ti: 1024 ** 4,
  Pi: 1024 ** 5,
  Ei: 1024 ** 6,
};

// Sistent 0.24.3's MemoryUsage parses memory/storage with `.replace('Ki', '')`,
// which throws when `ephemeral-storage` is omitted and miscalculates ratios for
// mixed Kubernetes quantity suffixes (e.g. Gi/Mi/m). Parse quantities here and
// render each calculable metric with Sistent's BBChart until Sistent handles them.
const parseQuantity = (quantity?: string) => {
  if (typeof quantity !== 'string') return NaN;
  const parts = /^([+-]?(?:\d+\.?\d*|\.\d+))(?:(e[+-]?\d+)|([a-z]*))$/i.exec(quantity);
  if (!parts) return NaN;

  const [, number, exponent, suffix] = parts;
  const multiplier = quantityMultipliers[suffix];
  return exponent ? Number(quantity) : multiplier === undefined ? NaN : Number(number) * multiplier;
};

const detailRow = (title: string, value: React.ReactElement) => (
  <KeyValueInRow key={title} Key={title} Value={value} />
);

const NodeResourceUsage = ({
  capacity,
  allocatable,
}: {
  capacity?: UsageQuantities;
  allocatable?: UsageQuantities;
}) => {
  const metrics = nodeResources.flatMap(([resource, name]) => {
    const total = parseQuantity(capacity?.[resource]);
    const available = parseQuantity(allocatable?.[resource]);
    if (!Number.isFinite(total) || total <= 0 || !(available >= 0 && available <= total)) {
      return [];
    }

    const percentage = Number((((total - available) / total) * 100).toFixed(2));
    const label = `${name} unavailable to pods`;
    return (
      <Box key={resource} role="group" aria-label={label} sx={{ textAlign: 'center' }}>
        <Typography variant="body1">{label}</Typography>
        <BBChart
          options={{
            data: { columns: [[name, percentage]], type: 'gauge' },
            gauge: { min: 0, max: 100, label: { format: (value) => `${value}%` } },
            size: { height: 150, width: 200 },
            legend: { show: false },
          }}
        />
      </Box>
    );
  });
  return metrics.length
    ? detailRow(
        'Resource Usage',
        <Box sx={{ display: 'flex', flexWrap: 'wrap', gap: 2 }}>{metrics}</Box>,
      )
    : null;
};

const renderResourceTable = (
  title: string,
  value: unknown,
  renderRows: (rows: Record<string, unknown>[]) => React.ReactElement,
) => {
  if (Array.isArray(value) && value.length > 0 && value.every(_.isPlainObject)) {
    return detailRow(title, renderRows(value));
  }
  const content =
    typeof value === 'string' ? (
      <Box component="pre" sx={{ m: 0, whiteSpace: 'pre-wrap' }}>
        {value}
      </Box>
    ) : (
      <JSONViewFormatter data={value} />
    );
  return detailRow(title, content);
};

const ResourceRows = ({ rows }: { rows: Record<string, unknown>[] }) => {
  const columns = _.uniq(rows.flatMap((row) => Object.keys(row))).map((name) => ({
    name,
    label: splitCamelCaseString(name),
    options: { sort: false },
  }));

  return (
    <TableDataFormatter
      mainTableCols={columns}
      mainTableData={rows.map((row) =>
        columns.map(({ name }) => {
          const cell = row[name];
          return _.isObject(cell) ? JSON.stringify(cell) : cell;
        }),
      )}
    />
  );
};

// Tied to Sistent 0.24.3's ContainerFormatter / OperatorDynamicFormatter copy
// button markup (`div + span > button.MuiIconButton-root`) to guard clipboard
// writes when Meshery is served over insecure HTTP or clipboard access is denied.
const CONTAINER_COPY_BUTTON_SELECTOR = 'div + span > button.MuiIconButton-root';

// Accessible disclosure wrapper replacing Sistent's CollapsibleSectionFormatter,
// which uses an icon-only button without an accessible name or aria-expanded.
const ContainerDisclosure = ({ title, children }: { title: string; children: React.ReactNode }) => {
  const [open, setOpen] = useState(false);

  return (
    <Box sx={{ my: 0.5 }}>
      <Box
        component="button"
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((prev) => !prev)}
        sx={{
          display: 'flex',
          alignItems: 'center',
          gap: 0.5,
          width: '100%',
          p: 0.5,
          border: 0,
          background: 'transparent',
          color: 'inherit',
          cursor: 'pointer',
          textAlign: 'left',
        }}
      >
        {open ? <ExpandMoreIcon fontSize="small" /> : <ChevronRightIcon fontSize="small" />}
        <Typography variant="body1" component="span">
          {title}
        </Typography>
      </Box>
      {open && <Box sx={{ pl: 2, pt: 0.5 }}>{children}</Box>}
    </Box>
  );
};

type ContainerSpec = React.ComponentProps<typeof ContainerFormatter>['containerSpec'] & {
  name: string;
  envFrom?: unknown[];
  workingDir?: string;
  securityContext?: Record<string, unknown>;
};

const ContainerList = ({ spec = [], status = [] }: { spec?: ContainerSpec[]; status?: any[] }) => {
  const [copyError, setCopyError] = useState<string | null>(null);

  const handleCopyCapture = async (event: React.MouseEvent) => {
    if (!(event.target instanceof Element)) return;
    const button = event.target.closest(CONTAINER_COPY_BUTTON_SELECTOR);
    if (!button) return;

    const text = button.parentElement?.previousElementSibling?.textContent;
    if (!text) return;

    event.stopPropagation();
    if (!navigator.clipboard?.writeText) {
      setCopyError('Copy is unavailable in this browser context.');
      return;
    }

    try {
      await navigator.clipboard.writeText(text);
      setCopyError(null);
    } catch {
      setCopyError('Copy failed: clipboard access was denied.');
    }
  };

  return (
    <Box onClickCapture={handleCopyCapture} sx={{ px: 1 }}>
      {copyError && (
        <Typography variant="caption" color="error" role="status" sx={{ display: 'block', mb: 1 }}>
          {copyError}
        </Typography>
      )}
      {spec.map((containerSpec) => {
        const containerStatus = status.find(({ name }) => name === containerSpec.name);
        const volumeMountSubpaths = containerSpec.volumeMounts
          ?.filter((mount) => _.has(mount, 'subPath') || _.has(mount, 'subPathExpr'))
          .map((mount) => _.pick(mount, ['name', 'mountPath', 'subPath', 'subPathExpr']));
        const specDetails = _.omitBy(
          {
            envFrom: containerSpec.envFrom,
            volumeMountSubpaths,
            workingDir: containerSpec.workingDir,
            securityContext: containerSpec.securityContext,
          },
          _.isEmpty,
        );
        const stateDetails = {
          ..._.omit(_.values(containerStatus?.state)[0], 'startedAt'),
          ..._.pick(containerStatus, ['ready', 'started', 'imageID']),
        };
        const details = {
          'Container Details': specDetails,
          'State Details': stateDetails,
          'Previous State': containerStatus?.lastState,
        };
        return (
          <ContainerDisclosure key={containerSpec.name} title={containerSpec.name}>
            <ContainerFormatter
              containerSpec={{
                ...containerSpec,
                env: containerSpec.env?.map(({ name, value, valueFrom }) => {
                  if (!valueFrom) return { name, value };
                  const references = Object.entries(valueFrom).map(([source, fields]) => {
                    const details = Object.entries(fields as Record<string, unknown>)
                      .map(([field, fieldValue]) => `${field}: ${fieldValue}`)
                      .join(', ');
                    return `${source}(${details})`;
                  });
                  return { name, value: references.join(', ') };
                }),
              }}
              containerStatus={
                containerStatus?.restartCount === 0
                  ? { ...containerStatus, restartCount: '0' }
                  : containerStatus
              }
            />
            {Object.entries(_.omitBy(details, _.isEmpty)).map(([label, data]) =>
              detailRow(label, <OperatorDynamicFormatter data={data} />),
            )}
          </ContainerDisclosure>
        );
      })}
    </Box>
  );
};

const renderContainers = (
  title: string,
  { spec = [], status = [] }: { spec?: ContainerSpec[]; status?: any[] } = {},
) => <KeyValueInRow Key={title} Value={<ContainerList spec={spec} status={status} />} />;

const renderList = (title: string, value: unknown) => (
  <KeyValueInRow
    Key={title}
    Value={
      Array.isArray(value) &&
      value.every((entry) => typeof entry === 'string' || typeof entry === 'number') ? (
        <ListFormatter data={value.map(String)} />
      ) : (
        <JSONViewFormatter data={value} />
      )
    }
  />
);

const propertyFormatter: FormatterMap = {
  status: (status) => <KeyValueInRow Key={'Status'} Value={<StatusFormatter status={status} />} />,
  usage: (value) => <NodeResourceUsage capacity={value.capacity} allocatable={value.allocatable} />,
  deeplinks: (value) => {
    return (
      <>
        {value.links.map((linkObj: any) => {
          const { label, nodeName, namespace, serviceAccount, resourceCategory } = linkObj;
          const name = nodeName || namespace || serviceAccount;
          if (!name) return null;
          return (
            <TextWithLinkFormatter
              key={label}
              title={label}
              value={name}
              variant="row"
              onClick={() => {
                return value.router.push(
                  {
                    pathname: value.router.pathname,
                    query: {
                      resourceCategory: resourceCategory || label,
                      resourceName: name,
                    },
                  },
                  undefined,
                  { shallow: true },
                );
              }}
            />
          );
        })}
      </>
    );
  },
  conditions: (value) => (
    <KeyValueInRow Key={'Conditions'} Value={<StatusFormatter status={value} />} />
  ),
  configData: (value) => (
    <KeyValueInRow Key={'Config Data'} Value={<CodeFormatter data={value} />} />
  ),
  labels: (value) => (
    <KeyValueInRow
      Key={'Labels'}
      Value={
        typeof value?.onClick === 'function' ? (
          <LabelFormatter
            data={value?.data}
            selectedLabels={value?.activeViewFilters ?? []}
            onClick={value.onClick}
          />
        ) : (
          <StatusFormatter status={value?.data} />
        )
      }
      showFold={value?.data?.length > 7}
    />
  ),
  annotations: (value) => (
    <KeyValueInRow
      Key={'Annotations'}
      Value={<StatusFormatter status={value} />}
      showFold={value?.length > 7}
    />
  ),
  totalCapacity: (value) => {
    // const readableData = Object.fromEntries(
    // Object.entries(value).map(([key, val]) => [key, convertToReadableUnit(parseInt(val))]),
    // );
    const readableData = value;
    return (
      <KeyValueInRow
        Key={'Capacity'}
        Value={
          <ColourContainer>
            <TableDataFormatter data={readableData} />
          </ColourContainer>
        }
      />
    );
  },
  totalAllocatable: (value) => {
    // const readableData = Object.fromEntries(
    //   Object.entries(value).map(([key, val]) => [key, convertToReadableUnit(parseInt(val))]),
    // );

    const readableData = value;
    return (
      <KeyValueInRow
        Key={'Allocatable'}
        Value={
          <ColourContainer>
            <TableDataFormatter data={readableData} />
          </ColourContainer>
        }
      />
    );
  },
  tolerations: (value) =>
    renderResourceTable('Tolerations', value, (rows) => (
      <ColourContainer>
        <ResourceRows rows={rows} />
      </ColourContainer>
    )),
  nodeSelector: (value) => renderList('Node Selector', value),
  selector: (value) => renderList('Selector', value),
  images: (value) => renderList('Images', value),
  finalizers: (value) => renderList('Finalizers', value),
  accessModes: (value) => renderList('Access Modes', value),
  loadBalancer: (value) => renderList('Load Balancer', value),
  rules: (value) => renderList('Rules', value),
  numberStates: (value) => {
    return <KeyValueInRow Key={'Number States'} Value={<NumberStateFormatter data={value} />} />;
  },
  initContainers: (value) => renderContainers('Init Containers', value),
  containers: (value) => renderContainers('Containers', value),
  podVolumes: (value) =>
    renderResourceTable('Pod Volumes', value, (rows) => {
      const volumes = rows.map(({ name, ...sources }) => ({
        name,
        ..._.mapValues(sources, (source, type) =>
          _.isObject(source)
            ? _.mapKeys(source, (_, field) => {
                if (type === 'projected' && field === 'sources') return 'projections';
                return field === 'name' ? 'sourceName' : field;
              })
            : source,
        ),
      }));
      const tables = extractPodVolumnTables(
        volumes as Parameters<typeof extractPodVolumnTables>[0],
      );
      return (
        <>
          {tables.map((table) => (
            <ColourContainer style={{ paddingInline: '1rem' }} key={table.key}>
              <Typography variant="body1">{splitCamelCaseString(table.key)}</Typography>
              <ResourceRows rows={table.rows} />
            </ColourContainer>
          ))}
        </>
      );
    }),
  connections: (value) => {
    return <KeyValueInRow Key={'Connections'} Value={<JSONViewFormatter data={value} />} />;
  },
  commands: (value) => <OperatorDynamicFormatter data={value} />,
  ingressRules: (value) => {
    return <KeyValueInRow Key={'Ingress Rules'} Value={<JSONViewFormatter data={value} />} />;
  },
  secret: (value) => {
    return <KeyValueInRow Key={'Secret'} Value={<SecretFormatter data={value} />} />;
  },
};
const ResourceDetailFormatData = ({ data }: ResourceFormatterProps) => {
  const formatterContextValue = React.useMemo(
    () => ({
      propertyFormatters: propertyFormatter,
    }),
    [],
  );

  return (
    <FormatterContext.Provider value={formatterContextValue}>
      <Grid2
        container
        style={{
          overflowWrap: 'break-word',
          gap: '0.3rem 1rem',
          flexDirection: 'column',
        }}
      >
        <ResourceDynamicFormatter data={data} />
      </Grid2>
    </FormatterContext.Provider>
  );
};

export default ResourceDetailFormatData;
