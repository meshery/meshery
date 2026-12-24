import React, { useState, useRef, useMemo, useCallback, memo } from 'react';
import {
  Grid2,
  Typography,
  IconButton,
  Paper,
  ClickAwayListener,
  Fade,
  Popper,
  styled,
  ReplyIcon,
} from '@sistent/sistent';
import { NoSsr } from '@sistent/sistent';
import {
  fortioResultToJsChartData,
  makeChart,
  makeOverlayChart,
  makeMultiChart,
} from '../lib/chartjs-formatter';
import bb, { areaStep, line } from 'billboard.js';
import {
  TwitterShareButton,
  LinkedinShareButton,
  FacebookShareButton,
  TwitterIcon,
  LinkedinIcon,
  FacebookIcon,
} from 'react-share';

const ChartTitle = styled(Typography)(({ theme }) => ({
  textAlign: 'center',
  fontSize: theme.spacing(1.75),
  marginBottom: theme.spacing(1),
}));

const ChartPercentiles = styled('div')({
  height: '100%',
  justifyContent: 'center',
  display: 'flex',
  position: 'relative',
  alignItems: 'center',
  transform: 'translateY(-30%)',
});

const ChartContainer = styled('div')({
  width: 'calc( 100% - 150px )',
});

const ChartWrapper = styled('div')({
  display: 'flex',
  flexWrap: 'no-wrap',
  justifyContent: 'center',
  alignItems: 'center',
});

const ShareIconButton = styled(IconButton)({
  transform: 'scaleX(-1)',
});

const SocialPopper = styled(Popper)(({ theme }) => ({
  maxWidth: theme.spacing(30),
  zIndex: theme.zIndex.modal + 1,
}));

const SocialPaper = styled(Paper)(({ theme }) => ({
  padding: theme.spacing(1),
}));

const SocialIconWrapper = styled('span')(({ theme }) => ({
  margin: theme.spacing(0.4),
}));

const ShareIconContainer = styled('div')({
  display: 'flex',
  justifyContent: 'flex-end',
});

function NonRecursiveConstructDisplayCells(data) {
  return Object.keys(data).map((el) => {
    if (typeof data[el]?.display?.value === 'string' && !data[el]?.display?.hide) {
      return (
        <>
          <b>{data[el].display?.key}</b>: {data[el].display?.value}
        </>
      );
    }
  });
}

function MesheryChart(props) {
  const chartRef = useRef(null);
  const chart = useRef(null);
  const percentileRef = useRef(null);
  const titleRef = useRef(null);

  const [socialExpand, setSocialExpand] = useState(false);
  const [anchorEl, setAnchorEl] = useState(null);
  const [socialMessage, setSocialMessage] = useState('');
  const resultsList = Array.isArray(props.data) ? props.data : [];

  const getSocialMessageForPerformanceTest = (rps, percentile) => {
    return `I achieved ${rps.trim()} RPS running my service at a P99.9 of ${percentile} ms using @mesheryio with @smp_spec! Find out how fast your service is with`;
  };

  const handleSocialExpandClick = (e, chartData) => {
    setAnchorEl(e.currentTarget);
    const toMs = (value) =>
      typeof value === 'number' && Number.isFinite(value)
        ? Number((value * 1000).toFixed(2))
        : undefined;
    const rawSingleRps = chartData?.options?.metadata?.qps?.display?.value?.split(' ')?.[1];
    const singleRps =
      rawSingleRps != null && rawSingleRps.trim() !== '' && Number.isFinite(Number(rawSingleRps))
        ? rawSingleRps
        : undefined;
    const singlePercentile = toMs(chartData?.percentiles?.[4]?.Value);
    let rps = singleRps;
    let percentile = singlePercentile;

    if (rps == null || percentile == null) {
      const fallbackResult = resultsList.find(
        (r) =>
          typeof r?.ActualQPS === 'number' &&
          Number.isFinite(r.ActualQPS) &&
          r?.DurationHistogram?.Percentiles?.some(
            (p) =>
              p?.Percentile === 99.9 && typeof p?.Value === 'number' && Number.isFinite(p.Value),
          ),
      );
      if (fallbackResult) {
        if (rps == null) {
          rps = String(fallbackResult.ActualQPS);
        }
        if (percentile == null) {
          const p999 = fallbackResult.DurationHistogram.Percentiles.find(
            (p) => p?.Percentile === 99.9,
          );
          percentile = toMs(p999?.Value);
        }
      }
    }

    setSocialMessage(
      rps != null && percentile != null
        ? getSocialMessageForPerformanceTest(String(rps), percentile)
        : 'Check out my Meshery performance test results with @mesheryio and @smp_spec!',
    );
    e.stopPropagation();
    setSocialExpand((prevState) => !prevState);
  };

  const singleChart = (rawdata, data) => {
    if (data == null || typeof data.StartTime === 'undefined') {
      return {};
    }
    return makeChart(fortioResultToJsChartData(rawdata, data));
  };

  const processChartData = (chartData) => {
    if (chartRef.current && chartRef.current !== null) {
      if (chartData && chartData.data && chartData.options) {
        const xAxes = [];
        const yAxes = [];
        const colors = {};
        const types = {};
        const axes = {};
        const axis = {};
        const yAxisTracker = {};
        const xAxisTracker = {};

        if (chartData.data && chartData.data.datasets) {
          chartData.data.datasets.forEach((ds, ind) => {
            // xAxis.push('x');
            const yAxis = [ds.label];
            const xAxis = [`x${ind + 1}`];
            xAxisTracker[ds.label] = `x${ind + 1}`;
            yAxisTracker[ds.yAxisID] = `y${ind > 0 ? ind + 1 : ''}`;
            axes[ds.label] = `y${ind > 0 ? ind + 1 : ''}`;

            ds.data.forEach((d) => {
              // if(ind === 0){
              xAxis.push(d.x);
              // }
              yAxis.push(d.y);
            });
            yAxes.push(yAxis);
            xAxes.push(xAxis);
            if (ds.cubicInterpolationMode) {
              // types[ds.label] = "spline";
            } else {
              types[ds.label] = areaStep();
            }
            colors[ds.label] = ds.borderColor; // not sure which is better border or background
          });
        }

        if (chartData.options.scales.xAxes) {
          chartData.options.scales.xAxes.forEach((ya) => {
            axis.x = {
              show: true,
              label: { text: ya.scaleLabel.labelString, position: 'outer-middle' },
            };
          });
        }
        if (chartData.options.scales.yAxes) {
          chartData.options.scales.yAxes.forEach((ya) => {
            axis[yAxisTracker[ya.id]] = {
              show: true,
              label: { text: ya.scaleLabel.labelString, position: 'outer-middle' },
            };
          });
        }

        const grid = {};

        if (Array.isArray(chartData.percentiles) && chartData.percentiles.length > 0) {
          // position: "middle"
          // position: "start"
          let reTrack = 0;
          const percentiles = chartData.percentiles
            .filter(
              (p) =>
                typeof p?.Value === 'number' &&
                Number.isFinite(p.Value) &&
                typeof p?.Percentile === 'number' &&
                Number.isFinite(p.Percentile),
            )
            .map(({ Percentile, Value }) => {
              const re = { value: (Value * 1000).toFixed(2), text: `p${Percentile}` };
              switch (reTrack % 3) {
                case 0:
                  // re.position
                  break;
                case 1:
                  re.position = 'middle';
                  break;
                case 2:
                  re.position = 'start';
                  break;
              }

              reTrack++;

              return re;
            });

          if (percentiles.length > 0) {
            grid.x = { lines: percentiles };
          }
        }

        const chartConfig = {
          bindto: chartRef.current,
          type: line(),
          data: {
            xs: xAxisTracker,
            columns: [...xAxes, ...yAxes],
            colors: { ...colors, 'Cumulative %': 'rgb(71,126,150)' },
            axes,
            types,
          },
          axis,

          grid,
          legend: { show: true },
          point: { r: 0, focus: { expand: { r: 5 } } },
          tooltip: { show: true },
        };
        if (!props.hideTitle) {
          if (resultsList.length == 4) {
            titleRef.current.innerText =
              chartData.options.title.text.slice(0, 2).join('\n') +
              '\n' +
              chartData.options.title.text[2].split('\n')[0];
            if (chartData.options.title.text[2])
              percentileRef.current.innerText = chartData.options.title.text[2]
                .split('\n')[1]
                .split('|')
                .join('\n');
          } else {
            titleRef.current.innerText = chartData.options.title.text.join('\n');
          }
        }

        chart.current = bb.generate(chartConfig);
      } else {
        chart.current = bb.generate({
          type: line(),
          data: { columns: [] },
          bindto: chartRef.current,
        });
      }
    }
  };

  const processMultiChartData = (chartData) => {
    // >= 3 datasets

    if (chartData && chartData.data && chartData.options) {
      const xAxes = [];
      const categories = [];
      const yAxes = [];
      const colors = [];
      const axes = {};
      const axis = {};
      let yTrack = 1;
      const yAxisTracker = {};
      // const xAxisTracker = {};

      if (chartData.data && chartData.data.datasets) {
        chartData.data.datasets.forEach((ds) => {
          // xAxis.push('x');
          const yAxis = [ds.label];
          // xAxisTracker[ds.label] = `x${ind+1}`;
          if (
            typeof ds.yAxisID !== 'undefined' &&
            typeof yAxisTracker[ds.yAxisID] === 'undefined'
          ) {
            yTrack++;
            yAxisTracker[ds.yAxisID] = `y${yTrack}`;
            axes[ds.label] = `y${yTrack}`;
          }
          // axes[ds.label] = `y${ind>0?ind+1:''}`;

          ds.data.forEach((d) => yAxis.push(d));
          yAxes.push(yAxis);
          colors[ds.label] = ds.borderColor; // not sure which is better border or background
        });
      }
      if (chartData.data && chartData.data.labels) {
        chartData.data.labels.forEach((l) => {
          categories.push(Array.isArray(l) ? l.join(' ') : String(l ?? ''));
        });
      }

      axis.x = {
        show: true,
        label: {},
        type: 'category',
        categories,
      };

      if (chartData.options.scales.yAxes) {
        chartData.options.scales.yAxes.forEach((ya) => {
          let lab;
          if (typeof yAxisTracker[ya.id] !== 'undefined') lab = yAxisTracker[ya.id];
          else lab = 'y';

          axis[lab] = {
            show: true,
            min: 0,
            label: {
              text: ya.scaleLabel.labelString,
              position: 'outer-middle',
            },
          };
        });
      }

      if (chartRef.current && chartRef.current !== null) {
        const chartConfig = {
          bindto: chartRef.current,
          data: {
            type: line(),
            columns: [...xAxes, ...yAxes],
            colors,
            axes,
          },
          axis,
          legend: { show: true, position: 'right' },
          point: { r: 3, focus: { expand: { r: 5 } } },
          tooltip: { show: true },
        };
        if (!props.hideTitle) {
          titleRef.current = chartData.options.title.text;
        }
        chart.current = bb.generate(chartConfig);
      }
    }
  };

  const chartData = useMemo(() => {
    let computedChartData;

    if (resultsList.length === 2) {
      computedChartData = makeOverlayChart(
        fortioResultToJsChartData(props.rawdata, resultsList[0]),
        fortioResultToJsChartData(props.rawdata, resultsList[1]),
      );
    } else if (resultsList.length > 2) {
      computedChartData = makeMultiChart(props.rawdata, resultsList);
    }

    if (typeof computedChartData === 'undefined') {
      const tmpData = resultsList.length === 1 ? resultsList[0] : {};
      computedChartData = singleChart(props.rawdata, tmpData);
    }

    return computedChartData;
  }, [props.data, props.rawdata]);

  const handleChartPercentilesRef = useCallback(
    (ch) => {
      percentileRef.current = ch;
      if (ch) {
        if (resultsList.length > 2) {
          processMultiChartData(chartData);
        } else {
          processChartData(chartData);
        }
      }
    },
    [chartData, props.data, props.hideTitle],
  );

  const hasEmptyHistogram = (r) =>
    !Array.isArray(r?.DurationHistogram?.Data) || r.DurationHistogram.Data.length === 0;
  const emptyIndices = resultsList
    .map((r, idx) => (hasEmptyHistogram(r) ? idx : -1))
    .filter((idx) => idx !== -1);
  const allResultsEmpty = resultsList.length > 0 && emptyIndices.length === resultsList.length;
  const getEmptyResultLabel = (idx) => {
    if (resultsList.length === 2) {
      return String.fromCharCode(65 + idx);
    }
    const rawLabel = chartData?.data?.labels?.[idx];
    if (Array.isArray(rawLabel)) {
      const joined = rawLabel.join(' ');
      if (joined.trim()) {
        return joined;
      }
    } else if (typeof rawLabel === 'string' && rawLabel.trim()) {
      return rawLabel;
    }
    return resultsList[idx]?.Labels?.trim() || `Result ${idx + 1}`;
  };
  const partialEmptyNotice =
    !allResultsEmpty && resultsList.length >= 2 && emptyIndices.length > 0
      ? `${emptyIndices.map(getEmptyResultLabel).join(', ')}: No latency samples`
      : null;

  return (
    <NoSsr>
      <ShareIconContainer>
        <ShareIconButton aria-label="Share" onClick={(e) => handleSocialExpandClick(e, chartData)}>
          <ReplyIcon />
        </ShareIconButton>
      </ShareIconContainer>
      <SocialPopper open={socialExpand} anchorEl={anchorEl} transition placement="bottom-end">
        {({ TransitionProps }) => (
          <ClickAwayListener onClickAway={() => setSocialExpand(false)}>
            <Fade {...TransitionProps} timeout={350}>
              <SocialPaper>
                <SocialIconWrapper>
                  <TwitterShareButton
                    url={'https://meshery.io'}
                    title={socialMessage}
                    hashtags={['opensource']}
                  >
                    <TwitterIcon size={32} />
                  </TwitterShareButton>
                </SocialIconWrapper>
                <SocialIconWrapper>
                  <LinkedinShareButton url={'https://meshery.io'} summary={socialMessage}>
                    <LinkedinIcon size={32} />
                  </LinkedinShareButton>
                </SocialIconWrapper>
                <SocialIconWrapper>
                  <FacebookShareButton
                    url={'https://meshery.io'}
                    quote={socialMessage}
                    hashtag={'#opensource'}
                  >
                    <FacebookIcon size={32} />
                  </FacebookShareButton>
                </SocialIconWrapper>
              </SocialPaper>
            </Fade>
          </ClickAwayListener>
        )}
      </SocialPopper>
      <div>
        <ChartTitle ref={titleRef} style={{ display: 'none' }} />
        <Grid2 container justifyContent="center" style={{ padding: '0.5rem' }} size="grow">
          {NonRecursiveConstructDisplayCells(chartData?.options?.metadata || {})?.map((el, i) => (
            <Grid2 key={`nri-${i}`} size={{ xs: 4 }}>
              {el}
            </Grid2>
          ))}
        </Grid2>
        {partialEmptyNotice ? (
          <Typography variant="body2" color="textSecondary" align="center">
            {partialEmptyNotice}
          </Typography>
        ) : null}
        <ChartWrapper>
          {allResultsEmpty ? (
            <Typography variant="body2" color="textSecondary" align="center">
              No latency samples
            </Typography>
          ) : (
            <ChartContainer ref={chartRef}></ChartContainer>
          )}
          <ChartPercentiles ref={handleChartPercentilesRef}>
            {resultsList.length === 1 ? (
              <div>
                <Typography style={{ whiteSpace: 'nowrap' }} gutterBottom>
                  Percentile Summary
                </Typography>
                <div>
                  {NonRecursiveConstructDisplayCells(
                    chartData?.options?.metadata?.percentiles?.display?.value || {},
                  ).map((el, i) => (
                    <div key={`percentile-${i}`}>{el}</div>
                  ))}
                </div>
              </div>
            ) : null}
          </ChartPercentiles>
        </ChartWrapper>
      </div>
    </NoSsr>
  );
}

// Identity-based memo contract: array props (rawdata/data) count as equal
// when their elements are identical, so callers passing fresh array literals
// such as `data={[result]}` do not rebuild the Billboard chart on every
// parent render. Callers must pass new element objects to change the chart;
// mutating an element in place is treated as unchanged.
const areMesheryChartPropsEqual = (prevProps, nextProps) => {
  const propKeys = new Set([...Object.keys(prevProps), ...Object.keys(nextProps)]);
  for (const key of propKeys) {
    const prevValue = prevProps[key];
    const nextValue = nextProps[key];
    if (prevValue === nextValue) {
      continue;
    }
    if (
      Array.isArray(prevValue) &&
      Array.isArray(nextValue) &&
      prevValue.length === nextValue.length &&
      prevValue.every((value, index) => value === nextValue[index])
    ) {
      continue;
    }
    return false;
  }
  return true;
};

export default memo(MesheryChart, areMesheryChartPropsEqual);
