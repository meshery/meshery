import * as React from 'react';
import {
  CustomTooltip,
  Typography,
  Box,
  IconButton,
  LaunchIcon,
  useTheme,
  Grid,
} from '@sistent/sistent';
import _ from 'lodash';
import { useContext } from 'react';
import { copyTextToClipboard } from '../../utils/clipboard';
import { isEmptyAtAllDepths } from '../../utils/objects';
import CopyIcon from '../../assets/icons/CopyIcon';
const FormatterContext = React.createContext({
  propertyFormatters: {},
});

/**
 * Context to store the level / depth of content in the formatter
 * @type {React.Context<number>}
 */
const LevelContext = React.createContext(0);

/**
 * Level context provider to autoincrement the level of content in the formatter
 * @param {React.PropsWithChildren<{}>} param0
 * @returns {React.ReactElement}
 */
const Level = ({ children }) => {
  const level = useContext(LevelContext);
  return <LevelContext.Provider value={level + 1}> {children} </LevelContext.Provider>;
};

/**
 * Pure function to format data
 * @returns {string}
 */
// Missing or unparsable timestamps render as a placeholder instead of the
// engine's "Invalid Date" string, which read as a bug wherever it appeared
// (e.g. a table cell for a record whose payload lacked the field).
const MISSING_DATE_PLACEHOLDER = '-';

const parseDate = (date) => {
  if (date === null || date === undefined || date === '') {
    return null;
  }
  // Already a Date (e.g. formatDateTime handing its parsed value to
  // formatDate/formatTime) — validate without cloning.
  const parsed = date instanceof Date ? date : new Date(date);
  return Number.isNaN(parsed.getTime()) ? null : parsed;
};

export const formatDate = (date) => {
  const parsed = parseDate(date);
  if (!parsed) {
    return MISSING_DATE_PLACEHOLDER;
  }
  const options = { year: 'numeric', month: 'short', day: 'numeric' };
  return parsed.toLocaleDateString('en-US', options);
};

export const formatTime = (date) => {
  const parsed = parseDate(date);
  if (!parsed) {
    return MISSING_DATE_PLACEHOLDER;
  }
  const options = { hour: 'numeric', minute: 'numeric', second: 'numeric' };
  return parsed.toLocaleTimeString('en-US', options);
};

export const formatDateTime = (date) => {
  const parsed = parseDate(date);
  if (!parsed) {
    return MISSING_DATE_PLACEHOLDER;
  }
  return `${formatDate(parsed)} ${formatTime(parsed)}`;
};

/**
 * Component to format the date
 * @param {object} param0
 * @returns {React.ReactElement}
 */
export const FormattedDate = ({ date }) => {
  return (
    <CustomTooltip title={formatDateTime(date)} placement="top">
      <div>
        <SectionBody
          body={formatDate(date)}
          style={{
            textTransform: 'capitalize',
          }}
        ></SectionBody>
      </div>
    </CustomTooltip>
  );
};

export const FormatId = ({ id }) => {
  const [copied, setCopied] = React.useState(false);
  const [isTooltipOpen, setIsTooltipOpen] = React.useState(false);
  const theme = useTheme();
  // truncates the id to 15 characters and adds an ellipsis and adds a clipboard copy button
  const timerRef = React.useRef(null);
  const unmountedRef = React.useRef(false);
  const operationRef = React.useRef(0);
  React.useEffect(() => {
    unmountedRef.current = false;
    return () => {
      unmountedRef.current = true;
      if (timerRef.current) clearTimeout(timerRef.current);
    };
  }, []);
  React.useLayoutEffect(() => {
    operationRef.current += 1;
    if (timerRef.current) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
    setCopied(false);
  }, [id]);
  const copyToClipboard = (e) => {
    e.stopPropagation();
    if (timerRef.current) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
    setCopied(false);
    const operation = ++operationRef.current;
    const displayId = id == null ? '' : String(id);
    if (!displayId) return;
    copyTextToClipboard(displayId, e.currentTarget.parentElement)
      .then(() => {
        if (unmountedRef.current || operationRef.current !== operation) return;
        if (timerRef.current) clearTimeout(timerRef.current);
        setCopied(true);
        timerRef.current = setTimeout(() => {
          setCopied(false);
          timerRef.current = null;
        }, 2000);
      })
      .catch(() => {
        if (unmountedRef.current || operationRef.current !== operation) return;
        if (timerRef.current) {
          clearTimeout(timerRef.current);
          timerRef.current = null;
        }
        setCopied(false);
      });
  };

  const displayId = id == null ? '' : String(id);
  const truncatedId = _.truncate(displayId, { length: 15 });
  return (
    <Box sx={{ display: 'flex', alignItems: 'center', gap: '0.25rem' }}>
      <CustomTooltip title={displayId} placement="top">
        <Typography
          variant="body2"
          style={{
            cursor: 'pointer',
            color: theme.palette.text.tertiary,
          }}
        >
          {truncatedId}
        </Typography>
      </CustomTooltip>
      <CustomTooltip
        title={copied ? 'Copied!' : 'Copy'}
        placement="top"
        // The HTTP copy fallback blurs the button, which would close the tooltip.
        open={copied || isTooltipOpen}
        onOpen={() => setIsTooltipOpen(true)}
        onClose={() => setIsTooltipOpen(false)}
      >
        <IconButton onClick={copyToClipboard} style={{ padding: '0.25rem' }}>
          <CopyIcon width="16px" height="16px" />
        </IconButton>
      </CustomTooltip>
    </Box>
  );
};

const columnSpan = (count: unknown) => {
  if (typeof count !== 'number' || !Number.isInteger(count) || count < 1 || count > 12) {
    return null;
  }
  return Math.floor(12 / count);
};

export const createColumnUiSchema = (options: any = {}) => {
  const { metadata, numCols } = options ?? {};
  if (!metadata || !numCols || typeof metadata !== 'object' || typeof numCols !== 'object') {
    return {};
  }
  const metadataKeys = Object.keys(metadata);
  const columnKeys = Object.keys(numCols);
  return metadataKeys.reduce((schema, key) => {
    schema[key] = columnKeys.reduce((colSpan, columnKey) => {
      const span = columnSpan(numCols[columnKey]);
      return span === null ? colSpan : { ...colSpan, [columnKey]: span };
    }, {});
    return schema;
  }, {});
};
export const Link = ({ href, title }) => {
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      style={{
        color: 'inherit',
        textDecorationLine: 'underline',
        cursor: 'pointer',
        marginBottom: '0.75rem',
      }}
    >
      {title}
      <sup>
        <LaunchIcon style={{ width: '16px', height: '16px' }} />
      </sup>
    </a>
  );
};

function getFormattedLink(url) {
  for (const formatter of Object.values(LinkFormatters)) {
    if (url.startsWith(formatter.base_url)) {
      return formatter.formatter(url);
    }
  }

  return LinkFormatters.DEFAULT.formatter(url);
}

export const LinkFormatters = {
  DOC: {
    base_url: 'https://docs.meshery.io',
    formatter: (link) => <Link title="Doc" href={link} />,
  },
  DEFAULT: {
    base_url: '',
    formatter: (link) => {
      const safeLink = typeof link === 'string' ? link : '';
      return <Link title={_.truncate(safeLink, { length: 30 })} href={safeLink} />;
    },
  },
};

// Splits sentence punctuation off the end of a matched URL, e.g. `https://host:6443,`.
// A closing parenthesis stays in the URL when it closes one opened inside the URL.
const splitTrailingPunctuation = (match: string): [string, string] => {
  let url = match;

  while (url) {
    if (/[.,;:!?"']$/.test(url)) {
      url = url.slice(0, -1);
      continue;
    }
    if (!url.endsWith(')')) break;
    let depth = 0;
    for (let i = 0; i < url.length - 1; i += 1) {
      if (url[i] === '(') depth += 1;
      else if (url[i] === ')' && depth > 0) depth -= 1;
    }
    if (depth > 0) break;
    url = url.slice(0, -1);
  }

  return [url, match.slice(url.length)];
};

export const TextWithLinks = ({ text, ...typographyProps }) => {
  if (text == null) return null;
  // Regular expression to find HTTP links in the text
  const linkRegex = /(https?:\/\/[^\s]+)/g;

  // Split the text into parts, alternating between text and link components
  const parts = typeof text === 'string' ? text.split(linkRegex) : [String(text)];

  // Map the parts to React elements
  const elements = parts.map((part, idx) => {
    if (part.match(linkRegex)) {
      // If the part is a link, wrap it in a Link component
      const [url, trailingText] = splitTrailingPunctuation(part);
      return (
        <React.Fragment key={idx}>
          {getFormattedLink(url)}
          {trailingText}
        </React.Fragment>
      );
    }
    return <span key={idx}>{part}</span>;
  });

  return <Typography {...typographyProps}> {elements}</Typography>;
};

export const KeyValue = ({ Key, Value, style }) => {
  const theme = useTheme();
  const formattedKey = String(Key ?? '').replaceAll('_', ' ');
  return (
    <div
      style={{
        display: 'flex',
        flexDirection: 'column',
        alignItems: 'flex-start',
        gap: '0.25rem',
        flexWrap: 'wrap',
      }}
    >
      <SectionBody
        body={formattedKey}
        style={{
          textTransform: 'capitalize',
          overflow: 'hidden',
          color: theme.palette.text.default,
        }}
      />

      {Value == null ? null : React.isValidElement(Value) ? (
        Value
      ) : (
        <SectionBody
          body={Value}
          style={{
            color: theme.palette.text.tertiary,
            textOverflow: 'ellipsis',
            wordBreak: 'break-word',
            overflow: 'hidden',
            ...style,
          }}
        />
      )}
    </div>
  );
};

export const SectionHeading = ({ children, isLevel, ...props }) => {
  const level = useContext(LevelContext);
  const fontSize = isLevel ? Math.max(0.9, 1.3 - 0.1 * level) + 'rem' : '1rem';
  const margin = isLevel ? Math.max(0.25, 0.55 - 0.15 * level) + 'rem' : 'inherit';

  return (
    <div style={{ marginBlock: margin }}>
      <Typography
        variant="body1"
        style={{
          fontWeight: 'bold !important',
          textTransform: 'capitalize',
          wordBreak: 'break-all',
          fontSize,
        }}
        {...props}
      >
        {children}
      </Typography>
    </div>
  );
};
export const SectionBody = ({ body, style = {} }) => {
  const theme = useTheme();
  return (
    <TextWithLinks
      variant="body1"
      style={{
        fontWeight: 'bold',
        wordWrap: 'break-word',
        color: theme.palette.text.tertiary,
        ...style,
      }}
      text={body}
    ></TextWithLinks>
  );
};
export const ArrayFormatter = ({ items, style }) => {
  const theme = useTheme();
  if (items == null) return null;
  // Normalize so a non-array value renders instead of crashing on .map, and
  // key by index because items may be objects or repeated strings.
  const safeItems = Array.isArray(items) ? items : [items];
  return (
    <ol
      style={{
        paddingInline: '1rem',
        paddingBlock: '0.25rem',
        margin: '0rem',
      }}
    >
      {safeItems.map((item, idx) => (
        <li
          key={`${typeof item === 'object' && item !== null ? 'obj' : String(item)}-${idx}`}
          style={{ color: theme.palette.text.tertiary, ...style }}
        >
          <Level>
            <DynamicFormatter data={item} />
          </Level>
        </li>
      ))}
    </ol>
  );
};

export function reorderObjectProperties(obj, order) {
  if (!_.isObject(obj) || obj == null) {
    return obj;
  }

  const orderedProperties = _.pick(obj, order);
  const remainingProperties = _.omit(obj, order);
  return { ...orderedProperties, ...remainingProperties };
}

const DynamicFormatter = ({ data, uiSchema, isLevel = true, style }) => {
  const { propertyFormatters } = useContext(FormatterContext);
  const level = useContext(LevelContext);

  if (_.isString(data) || _.isNumber(data) || _.isBoolean(data)) {
    return <SectionBody body={String(data)} style={style}></SectionBody>;
  }

  if (_.isArray(data)) {
    return <ArrayFormatter items={data} style={style} />;
  }

  if (_.isObject(data)) {
    return Object.entries(data).map(([title, data]) => {
      if (!title.trim() || isEmptyAtAllDepths(data)) {
        return null;
      }

      if (propertyFormatters?.[title]) {
        return (
          <Grid key={title} sm={12} {...(uiSchema?.[title] || {})}>
            {propertyFormatters[title](data, data)}
          </Grid>
        );
      }

      if (_.isString(data) || _.isNumber(data) || _.isBoolean(data)) {
        return (
          <Grid
            item
            key={title}
            sm={12}
            {...(uiSchema?.[title] || {})}
            spacing={3}
            style={{
              marginBlock: '0.4rem',
              maxWidth: title !== 'age' && 'fit-content',
              marginRight: '1rem',
            }}
          >
            <KeyValue key={title} Key={title} Value={String(data)} style={style} />
          </Grid>
        );
      }

      return (
        <Grid
          item
          key={title}
          sm={12}
          {...(uiSchema?.[title] || {})}
          style={{
            marginBlock: '0.25rem',
          }}
        >
          <SectionHeading level={level} isLevel={isLevel}>
            {title}
          </SectionHeading>
          <Level>
            <DynamicFormatter level={level + 1} data={data} style={style} />
          </Level>
        </Grid>
      );
    });
  }

  return null;
};

export const FormatStructuredData = ({
  propertyFormatters = {},
  data,
  uiSchema,
  isLevel,
  style,
}) => {
  if (isEmptyAtAllDepths(data)) {
    return null;
  }

  return (
    <FormatterContext.Provider
      value={{
        propertyFormatters: propertyFormatters,
      }}
    >
      <Grid
        container
        style={{
          flexDirection: 'column',
          wordBreak: 'break-word',
          overflowWrap: 'break-word',
        }}
      >
        <DynamicFormatter data={data} uiSchema={uiSchema} isLevel={isLevel} style={style} />
      </Grid>
    </FormatterContext.Provider>
  );
};
